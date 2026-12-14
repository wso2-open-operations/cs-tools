// Copyright (c) 2026 WSO2 LLC. (https://www.wso2.com).
//
// WSO2 LLC. licenses this file to you under the Apache License,
// Version 2.0 (the "License"); you may not use this file except
// in compliance with the License.
// You may obtain a copy of the License at
//
// http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing,
// software distributed under the License is distributed on an
// "AS IS" BASIS, WITHOUT WARRANTIES OR CONDITIONS OF ANY
// KIND, either express or implied.  See the License for the
// specific language governing permissions and limitations
// under the License.

package server

import (
	"context"
	"fmt"
	"log/slog"
	"sync"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/wso2-open-operations/cs-tools/entity-service/internal/alertqueue/servicebus"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/alertqueue/sqs"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/alertsource"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/config"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/domain"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/repository"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/service"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/smartincident"
)

// startAlertPipeline runs the SRE alert pipeline: the queue consumer reads Service Bus and SQS, stores each message's
// alerts in the alert table, has the alert processor decide them in the same worker, and only then acknowledges the
// message. It returns the function that stops it and waits for the messages in flight. A configuration that cannot start
// (a source config that does not parse, a queue that cannot be opened) refuses to start the service.
func startAlertPipeline(cfg *config.Config, db *pgxpool.Pool, incidents service.AlertIncidents) func() {
	transforms, err := alertsource.New()
	if err != nil {
		panic(fmt.Sprintf("alert pipeline: loading the alert source configs: %v", err))
	}
	priority, standard, closeQueues, err := openAlertQueues(cfg)
	if err != nil {
		panic(fmt.Sprintf("alert pipeline: %v", err))
	}
	processor := service.NewAlertProcessor(
		repository.NewAlertProcessorRepository(repository.NewScoped(db)),
		incidents,
		service.AlertProcessorConfig{
			Live:             cfg.AlertProcessorLive(),
			CallerID:         cfg.AlertProcessorCallerID,
			DefaultServiceID: cfg.IncidentDefaultServiceID,
			MaxIncidentAge:   cfg.AlertProcessorMaxIncidentAge,
			PortalBaseURL:    cfg.CSMPortalBaseURL,
			// A note mirrored to ServiceNow must not carry a portal path ServiceNow would resolve against itself.
			RelativeAlertLinks:    cfg.DataSource != config.DataSourcePostgresServiceNowDualWrite,
			RelatedIncidentWindow: cfg.AlertRelatedIncidentWindow,
		},
	)
	alertConsumer := service.NewAlertConsumer(repository.NewAlertRepository(repository.NewScoped(db)), processor,
		transforms, priority, standard, service.AlertConsumerConfig{Concurrency: cfg.AlertConsumerConcurrency})

	// alert is internal only: the consumer and the processor read and write it as the system.
	ctx, stop := context.WithCancel(repository.WithSystemIdentity(context.Background()))
	var wg sync.WaitGroup
	wg.Go(func() { alertConsumer.Run(ctx) })
	if cfg.SmartIncidentsEnabled() {
		smart := newSmartIncidentCreator(cfg, db, incidents)
		wg.Go(func() { smart.Run(ctx) })
		slog.Info("smart incidents running", "mode", cfg.AlertSmartIncidentMode, "window", cfg.AlertSmartGroupWindow,
			"pollInterval", cfg.AlertSmartIncidentPollInterval, "byCall", cfg.SmartIncidentsByCall(),
			"aiAuth", cfg.AlertSmartIncidentAITokenURL != "")
	}
	slog.Info("alert pipeline running", "live", cfg.AlertProcessorLive(), "alertingVersion", cfg.AlertingVersion,
		"priorityQueues", len(priority), "standardQueues", len(standard), "workers", cfg.AlertConsumerConcurrency,
		"maxIncidentAge", cfg.AlertProcessorMaxIncidentAge, "relatedIncidentWindow", cfg.AlertRelatedIncidentWindow)

	return func() {
		// A message in flight is stored, decided and completed; the rest go back to the queues.
		stop()
		wg.Wait()
		closeQueues()
	}
}

// newSmartIncidentCreator builds the smart incident creator: it groups the stored alerts of one service and environment
// by window and raises one incident per root-cause group, from csm-ai-integration-service's analysis. It runs beside
// the per-alert flow, which it never changes.
func newSmartIncidentCreator(cfg *config.Config, db *pgxpool.Pool, incidents service.AlertIncidents) *service.SmartIncidentCreator {
	ai := smartincident.NewClient(cfg.AlertSmartIncidentAIURL, smartincident.Credentials{
		TokenURL:     cfg.AlertSmartIncidentAITokenURL,
		ClientID:     cfg.AlertSmartIncidentAIClientID,
		ClientSecret: cfg.AlertSmartIncidentAIClientSecret,
	})
	return service.NewSmartIncidentCreator(
		repository.NewSmartIncidentCreatorRepository(repository.NewScoped(db)),
		ai,
		incidents,
		service.SmartIncidentCreatorConfig{
			Mode:               domain.SmartIncidentMode(cfg.AlertSmartIncidentMode),
			Window:             cfg.AlertSmartGroupWindow,
			PollInterval:       cfg.AlertSmartIncidentPollInterval,
			ByCall:             cfg.SmartIncidentsByCall(),
			CallerID:           cfg.AlertProcessorCallerID,
			DefaultServiceID:   cfg.IncidentDefaultServiceID,
			PortalBaseURL:      cfg.CSMPortalBaseURL,
			RelativeAlertLinks: cfg.DataSource != config.DataSourcePostgresServiceNowDualWrite,
		},
	)
}

// openAlertQueues opens every configured Service Bus and SQS queue, by tier, and returns the function that closes
// them. Nothing connects yet: Service Bus opens its connection on the first receive, and SQS has none.
func openAlertQueues(cfg *config.Config) (priority, standard []service.AlertQueue, closeAll func(), err error) {
	var closers []func(context.Context) error
	closeAll = func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		for i := len(closers) - 1; i >= 0; i-- {
			if err := closers[i](ctx); err != nil {
				slog.Warn("alert pipeline: closing a queue failed", "err", err)
			}
		}
	}
	if cfg.HasAlertServiceBus() {
		client, err := servicebus.NewClient(cfg.AlertServiceBusConnectionString)
		if err != nil {
			return nil, nil, closeAll, err
		}
		closers = append(closers, client.Close)
		for _, tier := range []struct {
			names []string
			out   *[]service.AlertQueue
		}{{cfg.AlertServiceBusPriorityQueues, &priority}, {cfg.AlertServiceBusStandardQueues, &standard}} {
			for _, name := range tier.names {
				q, err := client.Queue(name)
				if err != nil {
					closeAll()
					return nil, nil, func() {}, err
				}
				closers = append(closers, q.Close)
				*tier.out = append(*tier.out, q)
			}
		}
	}
	if cfg.HasAlertSQS() {
		client, err := sqs.NewClient(context.Background(), sqs.Config{
			Region:          cfg.AlertSQSResolvedRegion(),
			AccessKeyID:     cfg.AlertSQSAccessKeyID,
			SecretAccessKey: cfg.AlertSQSSecretAccessKey,
		})
		if err != nil {
			closeAll()
			return nil, nil, func() {}, err
		}
		for _, u := range cfg.AlertSQSPriorityQueueURLs {
			priority = append(priority, sqs.NewQueue(client, u, cfg.AlertSQSDeadLetterQueueURL))
		}
		for _, u := range cfg.AlertSQSStandardQueueURLs {
			standard = append(standard, sqs.NewQueue(client, u, cfg.AlertSQSDeadLetterQueueURL))
		}
	}
	return priority, standard, closeAll, nil
}
