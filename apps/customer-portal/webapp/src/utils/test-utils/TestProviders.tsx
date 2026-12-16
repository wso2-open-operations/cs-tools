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


import type { ReactElement, ReactNode } from "react";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import LoggerProvider from "@context/logger/LoggerProvider";
import { ErrorPageProvider } from "@context/error-page/ErrorPageContext";

/**
 * Creates a query client suited to unit tests: no retries, so a failing
 * request settles immediately instead of waiting out the backoff.
 *
 * @returns {QueryClient} A fresh client; create one per test to avoid shared cache.
 */
function createTestQueryClient(): QueryClient {
  return new QueryClient({
    defaultOptions: { queries: { retry: false }, mutations: { retry: false } },
  });
}

/**
 * Wraps children in the providers that most data hooks require
 * (logger, react-query client and error-page state).
 *
 * @param {object} props - Component props.
 * @param {ReactNode} props.children - Tree under test.
 * @param {QueryClient} [props.client] - Optional client; a fresh one is created otherwise.
 * @returns {ReactElement} The wrapped tree.
 */
export function TestProviders({
  children,
  client,
}: {
  children: ReactNode;
  client?: QueryClient;
}): ReactElement {
  const queryClient = client ?? createTestQueryClient();
  return (
    <LoggerProvider>
      <QueryClientProvider client={queryClient}>
        <ErrorPageProvider>{children}</ErrorPageProvider>
      </QueryClientProvider>
    </LoggerProvider>
  );
}
