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

// ABT case alert spaces (Alert Settings, CRE), driven through the real local
// stack: the browser, csm-portal-backend, entity-service and its Postgres.
//
//   1. An ABT's Team lead, who has no CRE Settings view, gets the section on
//      the CRE tab, adds a Draco space whose SLA alerts post at 75%, 90% and
//      100% (90% is a checkpoint of their own), submits it, and the database
//      holds exactly that; then removes it, and the database has it no more.
//   2. An engineer gets no section at all.
//
// Saving a space posts no card, so this never reaches Google Chat; the cards
// themselves are covered by scripts/csm-compose/abt-e2e.sh. It WRITES to the
// stack's Postgres (one space, its webhook naming a Chat space that does not
// exist), so it runs only when told which stack: set E2E_POSTGRES_CONTAINER
// (the local compose stack's is csm-platform-postgres-1). The space is removed
// before and after. It signs in through the local mock identity provider as
// the seeded people, no password involved.
//
//   E2E_NO_WEBSERVER=1 E2E_POSTGRES_CONTAINER=csm-platform-postgres-1 \
//     node_modules/.bin/playwright test tests/e2e/specs/team-schedule/abt-case-alerts.spec.ts

import { spawn } from "node:child_process";
import { expect, test, type Page } from "@playwright/test";

const POSTGRES_CONTAINER = process.env.E2E_POSTGRES_CONTAINER?.trim();
const LEAD = "draco.01@example.com";
const ENGINEER = "americas.02@example.com";
const MARKER = `ABTE2EUI${Date.now()}`;
const WEBHOOK = `https://chat.googleapis.com/v1/spaces/${MARKER}/messages?key=abt-e2e&token=abt-e2e`;
const SLA = "Cases: SLA alerts";

function psql(sql: string): Promise<string> {
  return new Promise((resolve, reject) => {
    const child = spawn("docker", [
      "exec", "-i", POSTGRES_CONTAINER ?? "", "psql", "-U", "postgres", "-d", "csm_platform",
      "-v", "ON_ERROR_STOP=1", "-q", "-t", "-A", "-f", "-",
    ]);
    let stdout = "";
    let stderr = "";
    child.stdout.on("data", (d: Buffer) => (stdout += d.toString()));
    child.stderr.on("data", (d: Buffer) => (stderr += d.toString()));
    child.on("error", reject);
    child.on("close", (code) =>
      code === 0 ? resolve(stdout.trim()) : reject(new Error(`psql exited ${code}: ${stderr}`)),
    );
    child.stdin.end(sql);
  });
}

// Every space this spec saved: its webhook names the MARKER space.
const OURS = `SELECT rule_id FROM abt_alert_rule_webhook WHERE webhook_url LIKE '%/spaces/ABTE2EUI%'`;

async function removeOurSpaces(): Promise<void> {
  await psql(`SELECT set_config('app.audit_actor', 'abt-e2e', false);
              DELETE FROM abt_alert_rule WHERE id IN (${OURS});`);
}

/** The saved space: its team and each option as kind:severities:levels. */
async function savedSpace(): Promise<string> {
  return psql(`
    SELECT coalesce(r.team_key, '') || ' ' || string_agg(o.kind || ':' || array_to_string(o.severities, '/') || ':' ||
           array_to_string(o.sla_levels, '/'), ' ' ORDER BY o.kind)
      FROM abt_alert_rule r JOIN abt_alert_rule_option o ON o.rule_id = r.id
     WHERE r.id IN (${OURS})
     GROUP BY r.id, r.team_key;`);
}

async function signIn(page: Page, email: string): Promise<void> {
  await page.goto("/team-schedule");
  const field = page.getByLabel("Email");
  await field.waitFor();
  await field.fill(email);
  await page.getByRole("button", { name: "Sign in" }).click();
  await expect(page.getByRole("heading", { name: "Team Schedule" })).toBeVisible({ timeout: 20_000 });
}

// Alert Settings, CRE. A reader with one family (a CRE lead) gets no family tabs.
async function openCREAlertSettings(page: Page): Promise<void> {
  await page.getByRole("tab", { name: /^Alert Settings/ }).click();
  const cre = page.getByRole("tablist", { name: "Family" }).getByRole("tab", { name: "CRE", exact: true });
  if (await cre.isVisible().catch(() => false)) await cre.click();
}

test.describe("ABT case alert spaces", () => {
  test.skip(
    !POSTGRES_CONTAINER,
    "writes to the stack under test: set E2E_POSTGRES_CONTAINER (local compose: csm-platform-postgres-1)",
  );

  test.beforeAll(removeOurSpaces);
  test.afterAll(removeOurSpaces);

  test("an ABT lead adds a space with an SLA checkpoint of their own, then removes it", async ({ page }) => {
    test.setTimeout(90_000);
    await signIn(page, LEAD);
    await openCREAlertSettings(page);
    await expect(page.getByText("ABT case alerts", { exact: true })).toBeVisible({ timeout: 20_000 });
    await page.getByRole("button", { name: "Add chat space for an ABT" }).click();

    const dialog = page.getByRole("dialog");
    // A new space starts on no ABT.
    await expect(dialog.getByRole("combobox", { name: /ABT/ })).toHaveValue(/choose/);
    await dialog.getByRole("combobox", { name: /ABT/ }).selectOption("draco");
    await dialog.getByRole("switch", { name: SLA }).check();
    const checkpoints = dialog.getByRole("group", { name: `${SLA} checkpoints` });
    // A new SLA alert starts at 50/75/100, the most there may be.
    await expect(checkpoints).toContainText("three max");
    await checkpoints.getByRole("button", { name: `Remove the 50% checkpoint from ${SLA}` }).click();
    await checkpoints.getByRole("combobox", { name: `New checkpoint for ${SLA}` }).selectOption("90");
    await checkpoints.getByRole("button", { name: `Add the checkpoint to ${SLA}` }).click();
    await expect(checkpoints).toContainText("three max");
    await dialog.getByPlaceholder(/v1\/spaces/).fill(WEBHOOK);
    await dialog.getByRole("button", { name: "Add to changes" }).click();
    await expect(dialog).toBeHidden();

    const rows = page.getByRole("table", { name: "ABT case alert spaces" }).getByRole("row");
    // Until it is saved a new space shows no webhook hint, only that it waits.
    await expect(rows.filter({ hasText: "New, waits for Submit" })).toHaveCount(1);
    await page.getByRole("button", { name: "Submit ABT changes" }).click();
    const row = rows.filter({ hasText: MARKER });
    await expect(page.getByText(/Saved 1 change/)).toBeVisible({ timeout: 20_000 });
    await expect(row).toContainText("SLA alerts 75/90/100%");
    await expect.poll(savedSpace).toBe("draco case_new:: case_sla::75/90/100 case_wow::");

    await row.getByRole("button", { name: /^Remove the / }).click();
    await row.getByRole("button", { name: "Remove", exact: true }).click();
    // The removal's own notice replaces the first save's, so the next "Saved"
    // can only be the removal's.
    await expect(page.getByText(/Saved 1 change/)).toBeHidden();
    await page.getByRole("button", { name: "Submit ABT changes" }).click();
    await expect(page.getByText(/Saved 1 change/)).toBeVisible({ timeout: 20_000 });
    await expect(row).toHaveCount(0);
    await expect.poll(savedSpace).toBe("");
  });

  test("an engineer gets no Alert Settings, so no ABT case alert spaces", async ({ page }) => {
    await signIn(page, ENGINEER);
    await expect(page.getByRole("tab", { name: /^Roster/ })).toBeVisible({ timeout: 20_000 });
    await page.waitForLoadState("networkidle");
    await expect(page.getByRole("tab", { name: /^Alert Settings/ })).toHaveCount(0);
    await expect(page.getByText("ABT case alerts", { exact: true })).toHaveCount(0);
  });
});
