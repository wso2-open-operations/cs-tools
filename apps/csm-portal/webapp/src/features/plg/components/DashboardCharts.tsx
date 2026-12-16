import { Grid, Stack, Typography, useTheme } from "@wso2/oxygen-ui";
import type { JSX } from "react";
import { useNavigate } from "react-router";

import type { CountByLabel, DashboardAnalytics } from "@features/plg/api/types";
import {
  CountBarChart,
  DonutChart,
  MultiLineChart,
  StackedBarChart,
  type StackSegment,
} from "@features/plg/components/charts";
import { LoadingBlock, SectionCard } from "@features/plg/components/common";
import { drilldownUrl, type DrilldownQuery } from "@features/plg/utils/drilldownRoute";
import { humanizeEnum } from "@features/plg/utils/format";

/** The labels the API uses for "the source never said". */
const PLACEHOLDERS = new Set(["NOT_RECORDED", "NOT_CLASSIFIED", "NOT_ASSESSED", "OTHER"]);

/** The email classes, always listed in this order. */
const EMAIL_CLASSES = ["CORPORATE", "PERSONAL", "DISPOSABLE", "INTERNAL"];

/** UNKNOWN is "could not tell" (retried by the job), not a class, so it is left out. */
function emailClasses(rows: CountByLabel[]): CountByLabel[] {
  const counts = new Map(rows.map((r) => [r.label, r.count]));
  const rest = rows.filter((r) => !EMAIL_CLASSES.includes(r.label) && r.label !== "UNKNOWN");
  return [...EMAIL_CLASSES.map((label) => ({ label, count: counts.get(label) ?? 0 })), ...rest];
}

/**
 * Reads a placeholder (or the folded OTHER) as words; a real value (a UTM campaign)
 * stays as is. `raw` keeps the label the API sent, which is what a click on the
 * segment has to ask the drill-down for.
 */
function readable<T extends { label: string }>(rows: T[]): Array<T & { raw: string }> {
  return rows.map((r) => ({ ...r, raw: r.label, label: PLACEHOLDERS.has(r.label) ? humanizeEnum(r.label) : r.label }));
}

/** The outcome a Qualified-by-campaign segment stands for, as the drill-down names it. */
const OUTCOME_OF = {
  eligible: "ELIGIBLE",
  monitor: "MONITOR",
  excluded: "EXCLUDED",
  notAssessed: "NOT_ASSESSED",
} as const;

/** A chart row, as the charts hand it back on a click. */
type Clicked = { label: string; raw?: string };

/** The period the overview is showing; present only for someone who may open the rows. */
export interface DrilldownScope {
  days: number;
  /** The start date the charts were counted from. */
  from: string;
}

/**
 * The PLG overview's charts. `data` is optional so each card shows its own
 * loading block. Qualified means the validation's eligibility outcome; a
 * registration not yet assessed shows as such so the totals add up.
 */
export function DashboardCharts({
  data,
  drilldown,
}: {
  data?: DashboardAnalytics;
  /**
   * When set, a click on a chart segment opens the registrations behind it on
   * their own page. Leave it out for someone who may see the charts but not the
   * registrations (the rows are the worklist's, the charts are counts only).
   */
  drilldown?: DrilldownScope;
}): JSX.Element {
  const theme = useTheme();
  const navigate = useNavigate();

  const open = (query: DrilldownQuery, title: string) =>
    drilldown ? navigate(drilldownUrl(query, title, drilldown.days, drilldown.from)) : undefined;

  /** The click handler for a category chart, or undefined when drill-down is off. */
  const pick = <T extends Clicked>(chart: string, dimension: DrilldownQuery["dimension"], humanize = false) =>
    drilldown
      ? (r: T) => {
          const raw = r.raw ?? r.label;
          open({ dimension, label: raw }, `${chart}: ${humanize ? humanizeEnum(raw) : r.label}`);
        }
      : undefined;
  const segments: Array<StackSegment<"eligible" | "monitor" | "excluded" | "notAssessed">> = [
    { key: "eligible", label: "Eligible", color: theme.palette.success.main },
    { key: "monitor", label: "Monitor", color: theme.palette.warning.main },
    { key: "excluded", label: "Excluded", color: theme.palette.error.main },
    { key: "notAssessed", label: "Not assessed", color: theme.palette.grey[500] },
  ];

  return (
    <Stack spacing={2}>
      <Grid container spacing={2}>
        <Grid size={{ xs: 12, md: 8 }}>
          <SectionCard fill title="Registration Trends">
            {data ? <MultiLineChart
                data={data.registrationsOverTime}
                onSelect={
                  drilldown
                    ? (bucket, series) =>
                        open(
                          { dimension: "registrationTrend", label: bucket, series: series ?? undefined },
                          series ? `Registrations on ${bucket} (${series})` : `Registrations on ${bucket}`,
                        )
                    : undefined
                }
              /> : <LoadingBlock height={280} />}
          </SectionCard>
        </Grid>
        <Grid size={{ xs: 12, md: 4 }}>
          <SectionCard fill title="Registrations by Region">
            {data ? <CountBarChart data={readable(data.registrationsByRegion)} onSelect={pick("Region", "region")} /> : <LoadingBlock />}
          </SectionCard>
        </Grid>
      </Grid>

      <Grid container spacing={2}>
        <Grid size={{ xs: 12, md: 4 }}>
          <SectionCard fill title="Registrations by Entry Product">
            {data ? <CountBarChart data={data.registrationsByEntryProduct} onSelect={pick("Entry product", "entryProduct")} /> : <LoadingBlock />}
          </SectionCard>
        </Grid>
        <Grid size={{ xs: 12, md: 4 }}>
          <SectionCard fill title="UTM Campaigns of the Registrations">
            {data ? <DonutChart data={readable(data.utmCampaigns)} solid onSelect={pick("UTM campaign", "utmCampaign")} /> : <LoadingBlock />}
          </SectionCard>
        </Grid>
        <Grid size={{ xs: 12, md: 4 }}>
          <SectionCard fill title="Email Classification by Registration">
            {data ? <DonutChart
                data={emailClasses(data.emailClassification)}
                humanize
                keepEmptyLabels
                onSelect={pick("Email classification", "emailClassification", true)}
              /> : <LoadingBlock />}
          </SectionCard>
        </Grid>
      </Grid>

      <Grid container spacing={2}>
        <Grid size={{ xs: 12, md: 4 }}>
          <SectionCard fill title="Registration Qualification Overview">
            {data ? <DonutChart
                data={data.qualificationOverview}
                humanize
                onSelect={pick("Qualification", "qualification", true)}
              /> : <LoadingBlock />}
          </SectionCard>
        </Grid>
        <Grid size={{ xs: 12, md: 8 }}>
          <SectionCard fill title="Qualified Registrations with UTM Campaign">
            {data ? (
              <StackedBarChart
                rows={readable(data.qualifiedByCampaign)}
                segments={segments}
                onSelect={
                  drilldown
                    ? (r, seg) =>
                        open(
                          { dimension: "qualifiedByCampaign", label: r.raw, outcome: OUTCOME_OF[seg.key] },
                          `${r.label}: ${seg.label}`,
                        )
                    : undefined
                }
              />
            ) : (
              <LoadingBlock />
            )}
          </SectionCard>
        </Grid>
      </Grid>

      <Grid container spacing={2}>
        <Grid size={{ xs: 12, md: 6 }}>
          <SectionCard fill title="Organisations by Activated Product">
            <Typography variant="caption" color="text.secondary" component="p" sx={{ mb: 1 }}>
              Created by tracking console access events: an organisation counts for a product the first time it
              opens that product's console, within its trial.
            </Typography>
            {data ? (
              <CountBarChart data={data.activationsByProduct} onSelect={pick("Activated product", "activatedProduct")} />
            ) : (
              <LoadingBlock />
            )}
          </SectionCard>
        </Grid>
      </Grid>
    </Stack>
  );
}
