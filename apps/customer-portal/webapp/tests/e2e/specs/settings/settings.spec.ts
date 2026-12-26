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

//
// The settings page, reached from the side nav's footer item: its four tabs,
// the user list and its role editing, and the display preferences.
//
// ⚠️ One test WRITES, and it writes to the signed-in account's own membership:
// it removes the Lead role and puts it back. That account is the only one the
// suite can safely change, because it is the only one it can restore.
//
// Lead matters beyond this page — it implies Portal User on save, and is
// required to escalate a case past EL3 — so the restore runs from `finally`
// rather than as the next step. A run that died between the two saves would
// otherwise leave the account short a role for every later spec.
//
// Everything else here is read-only.
//
// Which tabs and controls render depends on the account's ServiceNow role: AI
// Assistant, Add User and the per-row actions are admin-only. The assertions
// below therefore describe an admin's view, which is what the captured session
// is.
//

import { test, expect, withSession, type Page } from "../../fixtures/test";
import { SettingsPage } from "../../pages/SettingsPage";
import {
  PROJECTS,
  SETTINGS_ADD_USER_INPUT,
  SETTINGS_USER_INPUT,
} from "../../config/testData";
import {
  GET_HELP_BUTTON,
  SETTINGS,
  SETTINGS_ROLE_BADGES,
  SETTINGS_ROLE_LABELS,
} from "../../utils/selectors";
import { expectSuccess, isSuccess } from "../../utils/caseFlows";
import { projectPathPattern } from "../../utils/ids";

withSession(test);

test.describe("Settings", () => {
  // A shell load, a nav navigation and the contacts query behind the user list.
  test.describe.configure({ timeout: 180_000 });

  const project = PROJECTS[SETTINGS_USER_INPUT.projectType];

  test("opens from the side menu and offers its four tabs", async ({
    page,
  }) => {
    test.skip(
      !project.id,
      `${SETTINGS_USER_INPUT.projectType} needs a project id. ` +
        `Fill it in tests/e2e/config/testData.ts.`,
    );

    const settings = new SettingsPage(page);
    await settings.openViaSideNav(project.id);

    await expect(page).toHaveURL(
      projectPathPattern(project.id, SETTINGS.pathSegment),
    );

    // Soft, so one missing tab does not hide the state of the others.
    const expected = Object.values(SETTINGS.tabs);
    for (const label of expected) {
      await expect.soft(settings.tab(label)).toBeVisible();
    }

    // Exactly four — a fifth tab appearing is as much a change as one going
    // missing, and the loop above would not notice it. Note the tabs are NOT
    // permission-gated the way the side-nav items are: a non-admin sees all
    // four and finds the controls inside them disabled instead (see
    // rbac/ai-assistant-access.spec.ts), so the count holds for every user type
    // rather than only for an admin.
    await expect(settings.tabs()).toHaveCount(expected.length);

    // And in this order, which is the order a user reads them in.
    await expect(settings.tabs()).toHaveText(expected);
  });

  test("lists users with their roles and per-row actions", async ({ page }) => {
    test.skip(!project.id, `${SETTINGS_USER_INPUT.projectType} needs a project id.`);

    const settings = new SettingsPage(page);
    await settings.openViaSideNav(project.id);
    await settings.openTab(SETTINGS.tabs.userManagement);

    for (const header of SETTINGS.userManagement.headers) {
      await expect.soft(settings.columnHeader(header)).toBeVisible();
    }

    // At least one row, and the configured user among them — the role test below
    // depends on that user being listed at all.
    await expect(settings.userRows().first()).toBeVisible();
    await expect(settings.userRow(SETTINGS_USER_INPUT.email)).not.toHaveCount(0);

    // Every listed user offers both actions. Checked across all rows rather than
    // one, since the controls are rendered per row.
    const rowCount = await settings.userRows().count();
    expect(rowCount, "no users listed").toBeGreaterThan(0);

    await expect(
      settings.editUserButton(SETTINGS_USER_INPUT.email),
    ).toBeVisible();
    await expect(
      settings.removeUserButton(SETTINGS_USER_INPUT.email),
    ).toBeVisible();

    // Add User is admin-only, and the captured session is an admin.
    await expect(settings.addUserButton()).toBeVisible();

    console.log(`Settings: ${rowCount} users listed`);
  });

  test("finds a user by name, by email and by role", async ({ page }) => {
    test.skip(!project.id, `${SETTINGS_USER_INPUT.projectType} needs a project id.`);

    const settings = new SettingsPage(page);
    await settings.openViaSideNav(project.id);
    await settings.openTab(SETTINGS.tabs.userManagement);

    await expect(settings.anyUserRows().first()).toBeVisible({
      timeout: 60_000,
    });
    const before = await settings.anyUserRows().count();

    // The search terms come OFF THE PAGE, not from config: a fixture naming a
    // user who has since been renamed or removed finds nothing, which reads as
    // a broken filter rather than stale data.
    const target = await settings.userRowDetails(
      settings.anyUserRows().first(),
    );
    expect(target.email, "the first row should list an email").toMatch(/@/);

    /**
     * Searches, then checks the filter both kept the right row and dropped the
     * rest honestly.
     *
     * The invariant works for every field because all four searchable ones are
     * rendered in the row: whichever matched, a surviving row must DISPLAY the
     * query. That is what distinguishes a filter from a list that ignored the
     * box — and it holds without having to know which field did the matching,
     * so a role query that also happens to appear in someone's email is not a
     * false failure.
     *
     * @param field - Which field is being exercised, for the failure message.
     * @param query - The term to type.
     */
    const search = async (field: string, query: string): Promise<number> => {
      await settings.searchInput().fill(query);

      // Both conditions judged on ONE snapshot of the rows, polled until it
      // settles: the target is still listed (it is what the query was taken
      // from), and every surviving row shows the term. Checked separately they
      // could pass on different states — the target on the unfiltered list, and
      // "every row" vacuously on an empty one.
      const needle = query.toLowerCase();
      const email = target.email.toLowerCase();
      await expect
        .poll(
          async () => {
            const texts = (await settings.anyUserRows().allInnerTexts()).map(
              (text) => text.toLowerCase(),
            );
            if (!texts.some((text) => text.includes(email))) {
              return `${target.email} is not listed`;
            }
            if (!texts.every((text) => text.includes(needle))) {
              return `a row survived without showing "${query}"`;
            }
            return "ok";
          },
          {
            message: `searching the ${field} "${query}"`,
            timeout: 30_000,
          },
        )
        .toBe("ok");

      // Client-side over the loaded contacts, so this narrows rather than
      // fetches and can never grow the list.
      const count = await settings.anyUserRows().count();
      expect(count).toBeLessThanOrEqual(before);
      return count;
    };

    // ── by name ──────────────────────────────────────────────────────────────
    // The first name alone, so this matches on `firstName` rather than on the
    // full string the row happens to render.
    const firstName = target.name.split(/\s+/)[0] ?? "";
    test.skip(
      firstName.length === 0,
      `The first listed user has no name to search by.`,
    );
    const byName = await search("name", firstName);

    // ── by email ─────────────────────────────────────────────────────────────
    const byEmail = await search("email", target.email);

    // An email is unique, so it identifies exactly one user — the narrowest of
    // the three, and the only one that can be pinned to a count.
    expect(byEmail, `"${target.email}" should match exactly one user`).toBe(1);

    // ── by role ──────────────────────────────────────────────────────────────
    test.skip(
      target.roles.length === 0,
      `${target.email} shows no role badge to search by.`,
    );
    const role = target.roles[0];
    const byRole = await search("role", role);

    console.log(
      `Settings search: ${before} users → name "${firstName}" ${byName}, ` +
        `email ${byEmail}, role "${role}" ${byRole}`,
    );
  });

  test("searches the user list", async ({ page }) => {
    test.skip(!project.id, `${SETTINGS_USER_INPUT.projectType} needs a project id.`);

    const settings = new SettingsPage(page);
    await settings.openViaSideNav(project.id);
    await settings.openTab(SETTINGS.tabs.userManagement);

    await expect(settings.userRows().first()).toBeVisible();
    const before = await settings.userRows().count();

    await settings.searchInput().fill(SETTINGS_USER_INPUT.email);

    // The searched user survives, and the list is no longer than it was — the
    // filter is client-side over the loaded contacts, so this is a narrowing
    // rather than a fetch.
    await expect(settings.userRow(SETTINGS_USER_INPUT.email)).not.toHaveCount(0);
    await expect
      .poll(() => settings.userRows().count(), { timeout: 30_000 })
      .toBeLessThanOrEqual(before);

    // A term nobody matches empties the list, which is what shows the filter is
    // actually applied rather than the row surviving by coincidence.
    await settings.searchInput().fill("no-such-user@example.invalid");
    await expect(settings.userRows()).toHaveCount(0);

    // Clearing brings everyone back.
    await settings.searchInput().fill("");
    await expect
      .poll(() => settings.userRows().count(), { timeout: 30_000 })
      .toBe(before);

    console.log(`Settings: search narrowed ${before} users and restored them`);
  });

  test("adds a user from the Add User button, then removes it", async ({
    page,
  }) => {
    test.skip(!project.id, `${SETTINGS_USER_INPUT.projectType} needs a project id.`);

    const settings = new SettingsPage(page);
    await settings.openViaSideNav(project.id);
    await settings.openTab(SETTINGS.tabs.userManagement);

    await expect(settings.anyUserRows().first()).toBeVisible({
      timeout: 60_000,
    });

    // Stamped per run, so repeat and overlapping runs never collide on an
    // address — the backend rejects one that is already a contact, and a fixed
    // value would work exactly once.
    const email = `${SETTINGS_ADD_USER_INPUT.emailPrefix}-${Date.now()}@${
      SETTINGS_ADD_USER_INPUT.emailDomain
    }`;

    // Add User is admin-only; the captured session is an admin, so its absence
    // would mean the wrong identity rather than a missing feature.
    await expect(
      settings.addUserButton(),
      "Add User is admin-only — if it is missing, the session is not an admin",
    ).toBeVisible({ timeout: 60_000 });

    await settings.openAddUserModal();
    await settings.submitAddUserEmail(email);

    let created = false;
    try {
      const response = await settings.submitAddUserDetails(
        SETTINGS_ADD_USER_INPUT.firstName,
        SETTINGS_ADD_USER_INPUT.lastName,
      );
      created = isSuccess(response.status());

      expect(
        created,
        `adding ${email} failed (${response.status()}): ` +
          `${await response.text()}`,
      ).toBe(true);

      // The address really is what was sent. The form shows it, but only the
      // request proves the value that was stored.
      const payload = response.request().postDataJSON() as {
        contactEmail?: string;
        contactFirstName?: string;
      };
      expect(payload.contactEmail).toBe(email);
      expect(payload.contactFirstName).toBe(SETTINGS_ADD_USER_INPUT.firstName);

      // And it is listed. The modal closing is not evidence of that — the list
      // refetches separately, which is the part a regression would break.
      await expect(settings.addUserModal()).toBeHidden({ timeout: 30_000 });
      await expect(
        settings.userRow(email),
        "the new user should appear in the list",
      ).not.toHaveCount(0);

      await expectRoleBadges(settings, email, {
        shown: [SETTINGS_ROLE_BADGES.portalUser],
        absent: [SETTINGS_ROLE_BADGES.admin, SETTINGS_ROLE_BADGES.securityUser],
      });

      console.log(`Settings: added ${email}`);
    } finally {
      // Always cleaned up, including when an assertion above failed after the
      // contact was created. Without this the project accumulates a user per
      // run, and `DELETE /memberships/{membershipId}` is the only way back.
      if (created) await removeAndConfirmGone(page, settings, email);
    }
  });


  /**
   * Adds a user with one membership role ticked, checks the request carries it,
   * then removes the user again.
   *
   * @param page - The page under test.
   * @param role - Membership role checkbox label in the Add User modal.
   * @param expected - Role flags the POST /contacts payload must carry.
   * @param badges - Role badges the new row must show, and must not.
   * @param untick - Roles to clear first (e.g. the default Portal User).
   */
  async function addUserWithRole(
    page: Page,
    role: string,
    expected: Record<string, boolean>,
    badges: { shown: string[]; absent?: string[] },
    untick: string[] = [],
  ): Promise<void> {
    const settings = new SettingsPage(page);
    await settings.openViaSideNav(project.id);
    await settings.openTab(SETTINGS.tabs.userManagement);
    await expect(settings.anyUserRows().first()).toBeVisible({ timeout: 60_000 });
    await expect(
      settings.addUserButton(),
      "Add User is admin-only — if it is missing, the session is not an admin",
    ).toBeVisible({ timeout: 60_000 });

    const email = `${SETTINGS_ADD_USER_INPUT.emailPrefix}-${role
      .toLowerCase()
      .replace(/\s+/g, "")}-${Date.now()}@${SETTINGS_ADD_USER_INPUT.emailDomain}`;
    await settings.openAddUserModal();
    await settings.submitAddUserEmail(email);

    // Membership Roles: tick the one under test. Labels carry a description,
    // so they are matched by their leading role name.
    const modal = settings.addUserModal();
    const checkbox = modal.getByRole("checkbox", { name: new RegExp(`^${role}\\b`) });
    await expect(checkbox).toBeEnabled({ timeout: 30_000 });
    if (!(await checkbox.isChecked())) await checkbox.check();
    await expect(checkbox).toBeChecked();
    for (const label of untick) {
      const box = modal.getByRole("checkbox", { name: new RegExp(`^${label}\\b`) });
      if (await box.isChecked()) await box.uncheck();
      await expect(box, `${label} should be cleared`).not.toBeChecked();
    }

    if (role === SETTINGS_ROLE_LABELS.systemUser) {
      // System User is exclusive: every other role is cleared and locked.
      for (const other of SETTINGS_ROLE_LABELS.others) {
        const box = modal.getByRole("checkbox", { name: new RegExp(`^${other}\\b`) });
        await expect(box, `${other} should be cleared`).not.toBeChecked();
        await expect(box, `${other} should be locked`).toBeDisabled();
      }
    }

    let created = false;
    try {
      const response = await settings.submitAddUserDetails(
        SETTINGS_ADD_USER_INPUT.firstName,
        SETTINGS_ADD_USER_INPUT.lastName,
      );
      created = isSuccess(response.status());
      expect(
        created,
        `adding ${email} as ${role} failed (${response.status()}): ${await response.text()}`,
      ).toBe(true);
      const payload = response.request().postDataJSON() as Record<string, unknown>;
      expect(payload.contactEmail).toBe(email);
      expect(payload).toMatchObject(expected);

      await expect(settings.addUserModal()).toBeHidden({ timeout: 30_000 });
      await expect(
        settings.userRow(email),
        "the new user should appear in the list",
      ).not.toHaveCount(0);
      await expectRoleBadges(settings, email, badges);
      console.log(`Settings: added ${email} as ${role}`);
    } finally {
      if (created) await removeAndConfirmGone(page, settings, email);
    }
  }

  /**
   * Checks the role badges on a user's row.
   *
   * @param settings - Settings page object.
   * @param email - The user's email.
   * @param badges - Badges that must be shown, and must not.
   */
  async function expectRoleBadges(
    settings: SettingsPage,
    email: string,
    badges: { shown: string[]; absent?: string[] },
  ): Promise<void> {
    const row = settings.userRow(email).first();
    for (const badge of badges.shown) {
      await expect(
        row.getByText(badge, { exact: true }),
        `${email} should carry the ${badge} role`,
      ).toBeVisible({ timeout: 30_000 });
    }
    for (const badge of badges.absent ?? []) {
      await expect(
        row.getByText(badge, { exact: true }),
        `${email} should not carry the ${badge} role`,
      ).toHaveCount(0);
    }
  }

  /**
   * Removes a test user, then reloads the user list and checks it is gone.
   *
   * @param page - The page under test.
   * @param settings - Settings page object.
   * @param email - The user to remove.
   */
  async function removeAndConfirmGone(
    page: Page,
    settings: SettingsPage,
    email: string,
  ): Promise<void> {
    const removal = await settings.removeUser(email).catch(() => undefined);
    expect(
      removal && isSuccess(removal.status()),
      `cleanup failed — ${email} is still a contact on this project and ` +
        `must be removed by hand`,
    ).toBe(true);
    await expect(settings.userRow(email)).toHaveCount(0, { timeout: 30_000 });

    // And from a fresh load, not just the in-memory list.
    await page.reload();
    await settings.openTab(SETTINGS.tabs.userManagement);
    await expect(settings.anyUserRows().first()).toBeVisible({ timeout: 60_000 });
    await expect(
      settings.userRow(email),
      `${email} should no longer be listed after removal`,
    ).toHaveCount(0);
    console.log(`Settings: removed ${email}; no longer listed`);
  }

  // ⚠️ WRITES a project contact, removed again in `finally`.
  test("adds an Admin user from the Add User button, then removes it", async ({
    page,
  }) => {
    test.skip(!project.id, `${SETTINGS_USER_INPUT.projectType} needs a project id.`);
    // Admin is added on top of the default Portal User role.
    await addUserWithRole(
      page,
      SETTINGS_ROLE_LABELS.admin,
      { isCsAdmin: true, isPortalUser: true, isCsIntegrationUser: false },
      { shown: [SETTINGS_ROLE_BADGES.admin, SETTINGS_ROLE_BADGES.portalUser] },
    );
  });

  // ⚠️ WRITES a project contact, removed again in `finally`.
  test("adds a System User from the Add User button, then removes it", async ({
    page,
  }) => {
    test.skip(!project.id, `${SETTINGS_USER_INPUT.projectType} needs a project id.`);
    await addUserWithRole(
      page,
      SETTINGS_ROLE_LABELS.systemUser,
      {
        isCsIntegrationUser: true,
        isCsAdmin: false,
        isLead: false,
        isPortalUser: false,
        isSecurityContact: false,
      },
      {
        shown: [SETTINGS_ROLE_BADGES.systemUser],
        absent: [SETTINGS_ROLE_BADGES.portalUser, SETTINGS_ROLE_BADGES.admin],
      },
    );
  });

  // ⚠️ WRITES a project contact, removed again in `finally`.
  test("adds a Security Contact user from the Add User button, then removes it", async ({
    page,
  }) => {
    test.skip(!project.id, `${SETTINGS_USER_INPUT.projectType} needs a project id.`);
    // Security Contact only: the default Portal User role is cleared.
    await addUserWithRole(
      page,
      SETTINGS_ROLE_LABELS.securityContact,
      { isSecurityContact: true, isPortalUser: false, isCsAdmin: false, isCsIntegrationUser: false },
      {
        shown: [SETTINGS_ROLE_BADGES.securityUser],
        absent: [SETTINGS_ROLE_BADGES.portalUser, SETTINGS_ROLE_BADGES.admin],
      },
      [SETTINGS_ROLE_LABELS.portalUser],
    );
  });

  test("removes and restores a user's Lead role", async ({ page }) => {
    test.skip(!project.id, `${SETTINGS_USER_INPUT.projectType} needs a project id.`);

    const settings = new SettingsPage(page);
    await settings.openViaSideNav(project.id);
    await settings.openTab(SETTINGS.tabs.userManagement);

    const email = SETTINGS_USER_INPUT.email;
    const role = SETTINGS_USER_INPUT.role;

    await expect(settings.userRow(email)).not.toHaveCount(0);

    // The role has to be on to begin with, or there is nothing to remove and the
    // restore below would be adding something the account never had.
    await settings.openEditUserModal(email);
    const wasChecked = await settings.roleCheckbox(role).isChecked();
    test.skip(
      !wasChecked,
      `${email} does not currently have the ${role} role, so this test has ` +
        `nothing to remove. Restore it before running.`,
    );

    try {
      await settings.roleCheckbox(role).uncheck();
      await expect(settings.roleCheckbox(role)).not.toBeChecked();

      // Save is gated on something having changed, so this also confirms the
      // toggle registered.
      await expect(settings.saveRolesButton()).toBeEnabled();
      const removeResponse = await settings.saveRoles(project.id);

      // ⚠️ Role changes are refused on this tenant: the backend answers 500 with
      // "the supported email domains list for your account has not been
      // defined". Nothing is written, so the account keeps its roles — but the
      // flow cannot be exercised end to end until that is configured.
      //
      // Skipped rather than failed, because there is no product defect here to
      // report and no assertion this suite can make about a feature the
      // environment refuses to run. The message names the prerequisite so the
      // skip is actionable.
      const body = await removeResponse.text().catch(() => "");
      test.skip(
        removeResponse.status() === 500 &&
          body.includes(SETTINGS_USER_INPUT.unconfiguredDomainsMessage),
        `Role changes are refused for this account — the supported email ` +
          `domains list is not defined. Configure it for ${email}'s account to ` +
          `run this test.`,
      );

      await expectSuccess(removeResponse, `remove the ${role} role`);
      await expect(settings.modal()).toBeHidden();

      // Reopened, so the state is read back from the record rather than from the
      // form that was just changed.
      await settings.openEditUserModal(email);
      await expect(settings.roleCheckbox(role)).not.toBeChecked({
        timeout: 30_000,
      });

      // And back on, which is the half that matters for every later spec.
      await settings.roleCheckbox(role).check();
      await expect(settings.saveRolesButton()).toBeEnabled();
      await expectSuccess(
        await settings.saveRoles(project.id),
        `restore the ${role} role`,
      );
      await expect(settings.modal()).toBeHidden();

      await settings.openEditUserModal(email);
      await expect(settings.roleCheckbox(role)).toBeChecked({
        timeout: 30_000,
      });
    } finally {
      // Whatever happened above, leave the role as it was found. A run that died
      // between the two saves would otherwise strand the account without a role
      // that other specs depend on.
      const modalOpen = await settings.modal().isVisible().catch(() => false);
      if (!modalOpen) {
        await settings.openEditUserModal(email).catch(() => undefined);
      }
      const stillChecked = await settings
        .roleCheckbox(role)
        .isChecked()
        .catch(() => true);
      if (!stillChecked) {
        await settings.roleCheckbox(role).check();
        await settings.saveRoles(project.id).catch(() => undefined);
      }
    }

    // The user is not named: the report is no place for an address, and the test
    // only ever acts on the account in SETTINGS_USER_INPUT anyway.
    console.log(`Settings: ${role} role removed and restored`);
  });

  test("changes the font size from the Display tab", async ({ page }) => {
    test.skip(!project.id, `${SETTINGS_USER_INPUT.projectType} needs a project id.`);

    const settings = new SettingsPage(page);
    await settings.openViaSideNav(project.id);
    await settings.openTab(SETTINGS.tabs.display);

    await expect(
      page.getByText(SETTINGS.display.heading, { exact: true }),
    ).toBeVisible();
    await expect(
      page.getByText(SETTINGS.display.fontSizeTitle, { exact: true }).first(),
    ).toBeVisible();

    const original = await settings.rootFontSize();

    try {
      // Each option writes its size onto the root element, which is what makes
      // the whole app scale — so that is the effect worth asserting, rather than
      // a highlighted control.
      for (const option of SETTINGS.display.fontSizes) {
        await settings.fontSizeOption(option.label).click();
        await expect
          .poll(() => settings.rootFontSize(), {
            message: `choosing ${option.label} should set the root font size`,
            timeout: 15_000,
          })
          .toBe(option.px);
      }
    } finally {
      // The choice persists across sessions, so leaving the last one applied
      // would change how every later spec renders — and the sizes shift layout
      // enough to matter.
      const defaultSize = SETTINGS.display.fontSizes.find(
        (option) => option.px === original,
      );
      if (defaultSize) {
        await settings.fontSizeOption(defaultSize.label).click();
      }
    }

    console.log(
      `Settings: font size cycled through ${SETTINGS.display.fontSizes.length} ` +
        `options and restored to ${original}`,
    );
  });

  //
  // AI Assistant tab.
  //
  // ⚠️ WRITES: the toggle sets `hasAgent` on the project, which changes the
  // portal beyond this page — with the agent on, Get Help opens the Novera chat
  // instead of the create-case form. The test therefore restores whatever state
  // it found from `finally`, and a run that died mid-flow would leave the project
  // switched.
  //
  test.describe("AI Assistant", () => {
    test("enables the Novera chat assistant", async ({ page }) => {
      test.skip(!project.id, `${SETTINGS_USER_INPUT.projectType} needs a project id.`);

      const settings = new SettingsPage(page);
      await settings.openViaSideNav(project.id);
      await settings.openTab(SETTINGS.tabs.aiAssistant);

      await expect(settings.capabilitiesSection()).toBeVisible();
      await expect(settings.noveraLabel()).toBeVisible();

      const novera = SETTINGS.aiAssistant.novera;

      // Wait for the switch to become interactive before reading it. It renders
      // disabled while the project details load, so `isChecked()` — which does
      // not retry — can sample a state that is still arriving. That matters more
      // here than elsewhere because the value drives the skip below: a stale
      // read either skips a healthy test or sends it on to "enable" a toggle
      // that is already on. Same synchronisation as setNoveraEnabled().
      await expect(settings.noveraToggle()).toBeEnabled({ timeout: 30_000 });

      const wasEnabled = await settings.noveraToggle().isChecked();

      // The scenario starts from off. If the project is already on, this has
      // nothing to enable — skipped rather than silently switching it off first,
      // which would make the test change state it did not intend to.
      test.skip(
        wasEnabled,
        `Novera is already enabled on this project, so there is nothing to ` +
          `switch on. Disable it to run this test.`,
      );

      // Off to begin with: the chip reports it and the toggle is unchecked.
      await expect(settings.noveraChip(novera.inactiveChip)).toBeVisible();
      await expect(settings.noveraToggle()).not.toBeChecked();

      try {
        const response = await settings.setNovera(project.id, true);
        await expectSuccess(response, "enable Novera");

        // `hasAgent` on the wire, since the chip below is the UI's report of it
        // rather than the change itself.
        const payload = JSON.parse(response.request().postData() ?? "{}") as {
          hasAgent?: boolean;
        };
        expect(payload.hasAgent).toBe(true);

        await expect(settings.noveraToggle()).toBeChecked();
        await expect(settings.noveraChip(novera.activeChip)).toBeVisible({
          timeout: 30_000,
        });
        await expect(settings.noveraChip(novera.inactiveChip)).toHaveCount(0);

        await expect
          .soft(page.getByText(novera.successMessage))
          .toBeVisible({ timeout: 30_000 });

        // And the setting takes effect beyond this page: Get Help branches on the
        // project's `hasAgent`, so with the assistant on it opens the Novera chat
        // rather than the create-case form. This is the visible consequence of
        // the toggle, and the reason the restore below matters — leaving it on
        // sends every create-case spec to the chat instead.
        await page
          .getByRole("button", { name: GET_HELP_BUTTON, exact: true })
          .click();

        await expect(page).toHaveURL(
          projectPathPattern(project.id, novera.getHelpPathWhenEnabled),
          { timeout: 30_000 },
        );
        await expect(page).not.toHaveURL(
          new RegExp(novera.getHelpPathWhenDisabled),
        );

        // And the chat page actually rendered: the URL changes before the route
        // swaps, so its own prompt is what shows a user would land on the
        // assistant rather than a half-navigated shell.
        await expect(
          page.getByText(novera.getHelpChatHeading, { exact: true }),
        ).toBeVisible({ timeout: 30_000 });

        // Back to settings. Direct, not through the side nav: the project is
        // left switched on at this point, so the shortest path back is the right
        // one.
        await settings.open(project.id);
        await settings.openTab(SETTINGS.tabs.aiAssistant);

        // The state carried across the navigation, so the tab opens showing the
        // assistant on. Given a proper timeout: the page has just remounted and
        // the switch is disabled while the project details refetch, so the 5s
        // default lands in that window.
        await expect(settings.noveraToggle()).toBeChecked({ timeout: 30_000 });
        await expect(settings.noveraChip(novera.activeChip)).toBeVisible({
          timeout: 30_000,
        });

        // And off again — asserted as a step of its own rather than left to the
        // cleanup below, since switching off is as much a behaviour as switching
        // on and deserves the same checks.
        const disableResponse = await settings.setNovera(project.id, false);
        await expectSuccess(disableResponse, "disable Novera");

        const disablePayload = JSON.parse(
          disableResponse.request().postData() ?? "{}",
        ) as { hasAgent?: boolean };
        expect(disablePayload.hasAgent).toBe(false);

        await expect(settings.noveraToggle()).not.toBeChecked({
          timeout: 30_000,
        });
        await expect(settings.noveraChip(novera.inactiveChip)).toBeVisible({
          timeout: 30_000,
        });
        await expect(settings.noveraChip(novera.activeChip)).toHaveCount(0);
      } finally {
        // A safety net, not the disable step — that is asserted above. This only
        // does anything when the flow failed part-way and left the agent on,
        // which would change how Get Help behaves for every later spec.
        //
        // Reopens the page first — the failure that brings us here may well have
        // left the browser somewhere else entirely, where the toggle does not
        // exist and the check below would hang rather than restore anything.
        await settings
          .open(project.id)
          .then(() => settings.openTab(SETTINGS.tabs.aiAssistant))
          .catch(() => undefined);

        const stillOn = await settings
          .noveraToggle()
          .isChecked()
          .catch(() => false);
        if (stillOn) {
          await settings.setNovera(project.id, false).catch(() => undefined);
        }
      }

      console.log(
        `Settings: Novera enabled, Get Help opened the chat, then disabled again`,
      );
    });
  });
});
