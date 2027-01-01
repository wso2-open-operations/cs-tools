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
// How the UI is addressed: accessible names, element ids, and test ids.
// Environment-specific data (project ids, form values) lives in
// `../config/testData.ts`.
//

/** Accessible name of the header control that starts the issue/case flow.
 * Rendered by GetHelpDropdown as a split button: this is the primary half
 * (aria-label="Get Help"), which goes straight to the flow. The other half
 * ("More help options") opens the Issue / Service Request / Security Report
 * menu. */
export const GET_HELP_BUTTON = "Get Help";

import { RECORD_ID_PATTERN } from "./ids";

/** Case-creation form. Its field labels are sibling <Typography> nodes rather
 * than real <label for>, so `getByLabel` does not work here — the MUI Selects
 * are located by the placeholder text their `renderValue` emits, and the
 * inputs by their stable ids. */
/**
 * The header account menu (`UserProfile.tsx`).
 *
 * Rendered on every page, so it belongs to no one feature.
 *
 * ⚠️ The sign-out item reads "Log out", not "Sign out" — the app is not
 * self-consistent here, since the destination is Asgardeo's SIGN-IN page. Use
 * the constant rather than either phrase.
 */
export const ACCOUNT_MENU = {
  /** The avatar button that opens the menu. */
  trigger: "Account",
  profileItem: "Profile",
  logoutItem: "Log out",
  /** The modal the Profile item opens; its dialog is labelled by this heading. */
  profileModalTitle: "Profile",
  /** Dismisses the profile modal without saving. ⚠️ The modal shows Full Name
   * and Email as DISABLED TEXTBOXES, so their contents are input
   * values — `getByText` cannot see them. */
  closeButton: "Close profile",
  /** The profile modal's time zone `Select` (aria-label "Time Zone"). */
  timeZoneSelect: "Time Zone",
  /** Shown in the select when the profile has no time zone. */
  timeZonePlaceholder: "Select timezone",
  saveButton: "Save Changes",
} as const;

/**
 * Guard states shown when a project lacks a feature.
 *
 * These are what a DEEP LINK hits: the routes in App.tsx are not individually
 * permission-guarded — they all sit under ProjectGuard, which only resolves the
 * project — so each page decides for itself what to render without its feature.
 * Hiding the side-nav item is therefore not the same as blocking the route, and
 * these messages are the only thing standing between a typed URL and a feature
 * the project does not have.
 *
 * ⚠️ Verified live 2026-10-08: only SOME routes implement one. See the findings
 * in specs/cross-cutting/permission-deep-link.spec.ts.
 */
export const PERMISSION_GUARDS = {
  serviceRequests: "Service requests are not available for this project type.",
  securityReportAnalysis:
    "Security report analysis is not available for this project type.",
} as const;

/**
 * The Asgardeo sign-in page, for specs that assert the app sent a user there.
 *
 * Ids rather than roles: the hosted page's fields carry no labels or accessible
 * names, which is also why LoginPage addresses them this way.
 */
export const LOGIN = {
  usernameInput: "#usernameUserInput",
  passwordInput: "#password",
} as const;

export const CREATE_CASE = {
  heading: "Complete Case Details",
  /** Shown under Product Version when the chosen deployment has no products
   * attached. The rest of the form does not render until a product is picked,
   * so a deployment in this state blocks case creation entirely — and the
   * project's deployments are not uniform: the auto-created "Automation Test
   * Deployment <timestamp>" records left by the add-deployment spec frequently
   * have none. */
  noProductsMessage: "No products found for this deployment.",
  /** The route the form lives at, under a project. Shared with the
   * chat-originated variant, which is why the form arrives pre-populated. */
  pathSegment: "support/chat/create-case",
  submitButton: "Create Support Case",
  successMessage: "Case created successfully",
  /** Maximum title length enforced by CreateCasePage's handleSubmit and shown
   * by the Title field's counter. */
  titleMaxLength: 160,
  titleCounter: /^\d+\/160$/,
  titleTooLongError: "Title must be 160 characters or fewer.",
  /** Banner messages from `showError` when submit validation rejects. */
  validationErrors: {
    missingTitle: "Please enter a case title.",
    missingDescription: "Please enter a description.",
    missingDeployment: "Please select a deployment type.",
    missingProduct: "Please select a product version.",
  },
  placeholders: {
    deployment: "Select Deployment...",
    /** Reads "Select deployment first" until a deployment is chosen, and
     * "Select Product..." on Cloud Support projects. */
    productVersion: /Select Product Version|Select Product|Select deployment first/,
    /** The gate specifically: shown while the product field is waiting on a
     * deployment. It disappears once one is chosen — including when the
     * deployment has exactly one product and the form auto-selects it, which is
     * why "the product placeholder is now enabled" is NOT a safe assertion. */
    productGatedOnDeployment: "Select deployment first",
  },
  ids: {
    title: "#title",
    issueType: "#issue-type-select",
    severity: "#severity-level-select",
  },
  testIds: {
    /** Lexical rich-text editor — a contenteditable, not an <input>. */
    description: "case-description-editor",
  },
} as const;

/** Side navigation. Items are buttons inside the sidebar landmark; which ones
 * render depends on the project's feature flags (see SideBar.tsx). */
export const SIDE_NAV = {
  /** The header's sidebar toggle (Oxygen `HeaderToggle`); its label flips
   * with the state it would switch to. */
  expandToggle: "Expand sidebar",
  collapseToggle: "Collapse sidebar",
  /** The app's sidebar wrapper; Oxygen's own sidebar is the `complementary`
   * inside it, and is the element whose width the toggle changes. */
  sidebarTestId: "app-sidebar",
  /** Oxygen's sidebar widths in px (COLLAPSED_SIDEBAR_WIDTH, SIDEBAR_WIDTH). */
  collapsedWidthPx: 64,
  expandedWidthPx: 250,
  /**
   * The route each item opens, relative to `/projects/{id}/`.
   *
   * Taken from APP_SHELL_NAV_ITEMS, where every gated item's path is its label
   * slugified. Settings is not in that list — it is a footer link — and carries
   * its own path.
   */
  paths: {
    Dashboard: "dashboard",
    Support: "support",
    Operations: "operations",
    Updates: "updates",
    "Security Center": "security-center",
    Engagements: "engagements",
    "Usage & Metrics": "usage-metrics",
    "Project Details": "project-details",
    Announcements: "announcements",
    Settings: "settings",
  } as Record<string, string>,
  items: {
    dashboard: "Dashboard",
    support: "Support",
    operations: "Operations",
    updates: "Updates",
    securityCenter: "Security Center",
    engagements: "Engagements",
    usageMetrics: "Usage & Metrics",
    projectDetails: "Project Details",
    announcements: "Announcements",
    settings: "Settings",
  },
} as const;

/** Project details page (`/projects/:projectId/project-details`), reached from
 * the side nav. Its tabs are Overview, Deployments and Time Tracking. */
export const PROJECT_DETAILS = {
  navItem: "Project Details",
  pathSegment: "project-details",
  tabs: {
    overview: "Overview",
    deployments: "Deployments",
    timeTracking: "Time Tracking",
  },
} as const;

/** Overview tab of the project details page.
 *
 * Every entry below is a rendered label rather than a value: the values are
 * environment data (dates, tiers, hours) that change, so specs assert the
 * fields are present and populated rather than pinning them. */
export const PROJECT_OVERVIEW = {
  sections: {
    projectInformation: "Project Information",
    contactInformation: "Contact Information",
    serviceHoursAllocations: "Service Hours Allocations",
  },
  labels: {
    projectName: "Project Name",
    createdDate: "Created Date",
    supportTier: "Support Tier",
    goLiveDate: "Go Live Date",
    subscriptionPeriod: "Subscription Period",
    start: "Start",
    end: "End",
    remaining: "Remaining",
    accountManager: "Account Manager",
    queryHours: "Query Hours",
  },
  /** Rendered in place of a value the API did not return — see the `"--"`
   * fallbacks in ProjectInformationCard. */
  emptyValue: "--",
} as const;

/** Add Deployment modal, opened from the Deployments tab.
 *
 * Unusually for this app the fields have real ids and associated labels, so no
 * structural locators are needed here. */
export const ADD_DEPLOYMENT = {
  openButton: "Add Deployment",
  dialogTitle: "Add New Deployment",
  /** The modal's confirm control carries the same name as the button that opens
   * it, so it must be scoped to the dialog. */
  submitButton: "Add Deployment",
  ids: {
    name: "#deployment-name",
    type: "#deployment-type",
    description: "#deployment-description",
  },
} as const;

/** Settings page (`/projects/:projectId/settings`), reached from the side nav's
 * footer item.
 *
 * Which tabs render depends on the signed-in user's ServiceNow role: AI
 * Assistant is admin-only, as are the Add User button and the per-row actions
 * (`canAddOrRemoveUsers`). */
export const SETTINGS = {
  navItem: "Settings",
  pathSegment: "settings",
  tabs: {
    userManagement: "User Management",
    aiAssistant: "AI Assistant",
    registryTokens: "Registry Tokens",
    display: "Display",
  },
  userManagement: {
    /** Column headers of the user list. */
    headers: ["User", "Role", "Status", "Actions"],
    searchPlaceholder: "Search users by name, email, or role...",
    /**
     * The four fields the search filters on — and the reason the placeholder's
     * promise is checkable.
     *
     * `SettingsUserManagement` matches the query, lowercased, against the
     * contact's email, firstName, lastName, and the joined labels of its role
     * badges. All four are RENDERED in the row, which gives a single invariant
     * covering every search: a row that survives must display the query
     * somewhere in its text, whichever field actually matched.
     *
     * Client-side over the already-loaded contacts, so searching narrows the
     * list without issuing a request.
     */
    searchFields: ["email", "firstName", "lastName", "role badges"],
    /** Shown in place of a name the contact does not have (NULL_PLACEHOLDER). */
    nullPlaceholder: "--",
    /** Every label `getRoleBadges` can put on a row. A role search matches
     * against these, so a query has to be one of them to filter by role. */
    roleLabels: [
      "Admin",
      "Lead",
      "System User",
      "Portal User",
      "Security User",
      "Partner",
    ],
    addUserButton: "Add User",
    /**
     * The two-step Add User modal (`AddUserModal.tsx`).
     *
     * Step 1 takes an email and VALIDATES it server-side before step 2 opens —
     * so a rejected address never reaches the details form, and the modal stays
     * on step 1 showing the backend's own message.
     *
     * Step 2 pre-fills the name when the address already belongs to a known
     * contact, and leaves it blank otherwise.
     */
    addUserModal: {
      title: "Add New User",
      emailPlaceholder: "user@company.com",
      nextButton: "Next",
      /** While the email is being validated; the control is disabled meanwhile. */
      validatingButton: "Validating...",
      firstNamePlaceholder: "Enter first name",
      lastNamePlaceholder: "Enter last name",
      backButton: "Back",
      submitButton: "Send Invitation",
      /** While the POST is in flight. */
      sendingButton: "Sending...",
      cancelButton: "Cancel",
    },
    /** The confirmation shown by the per-row Remove control. */
    removeUserModal: {
      title: "Remove User",
      confirmButton: "Yes, Remove",
      busyButton: "Removing...",
      cancelButton: "Cancel",
    },
    editUserButton: "Edit user",
    removeUserButton: "Remove user",
    editModal: {
      title: "Edit User Roles",
      saveButton: "Save Changes",
      cancelButton: "Cancel",
      /** Role checkboxes, by their rendered label. */
      roles: {
        admin: "Admin",
        lead: "Lead",
      },
    },
  },
  aiAssistant: {
    /** The section the toggles sit under. */
    capabilitiesSection: "Support Capabilities",
    novera: {
      label: "AI Chat Assistant (Novera)",
      /** The chip beside the label, which reports the current state. */
      activeChip: "Active",
      inactiveChip: "Inactive",
      /** The Switch is labelled through `aria-labelledby`, so its accessible name
       * is the section's label text. */
      toggleName: "AI Chat Assistant (Novera)",
      successMessage: "AI Chat Assistant (Novera) was updated successfully.",
      /** Shown on the AI Assistant tab to anyone without the ServiceNow
       * customer_admin role. The tab itself is visible to everyone — it is the
       * SWITCH that is gated, by being rendered disabled, so a non-admin sees
       * the setting and cannot change it. */
      adminOnlyHint: "Users with Admin role can only update this setting",
      /**
       * Where Get Help leads once the assistant is on.
       *
       * `handleIssue` in GetHelpDropdown branches on the project's `hasAgent`:
       * with it on the header's Get Help opens the Novera chat, with it off the
       * create-case form. So this toggle decides that route, which is why the
       * settings test follows it through.
       */
      getHelpPathWhenEnabled: "support/chat/describe-issue",
      getHelpPathWhenDisabled: "support/chat/create-case",
      /** The chat page's own prompt (DescribeIssuePage), which is what a user
       * sees when the assistant is on — the URL alone does not show the page
       * rendered. */
      getHelpChatHeading: "What can we help you with?",
    },
  },
  display: {
    heading: "Display Preferences",
    fontSizeTitle: "Font Size",
    /** Each option's control is labelled "Font size: <label>", and choosing one
     * sets `document.documentElement.style.fontSize` to the matching value. */
    fontSizeOption: (label: string) => `Font size: ${label}`,
    fontSizes: [
      { label: "Small", px: "13px" },
      { label: "Default", px: "16px" },
      { label: "Large", px: "18px" },
      { label: "Extra Large", px: "20px" },
    ],
  },
} as const;

/** Updates page (`/projects/:projectId/updates`), reached from the side nav.
 *
 * The page is the All Updates tab: a filter row over update levels, plus results.
 * The four selects cascade — version needs a product, the start level needs a
 * version, the end level needs a start — and Search stays disabled until all
 * four are set. */
export const UPDATES = {
  navItem: "Updates",
  pathSegment: "updates",
  sectionTitle: "Search Update Levels",
  labels: {
    product: "Product Name *",
    version: "Product Version *",
    startLevel: "Starting Update Level *",
    endLevel: "Ending Update Level *",
  },
  ids: {
    product: "all-updates-product",
    version: "all-updates-version",
    startLevel: "all-updates-start",
    endLevel: "all-updates-end",
  },
  searchButton: "Search",
  /** Disabled until something is selected or a search has been run
   * (`canClear`). Clearing resets the filters, the search and the URL. */
  clearFiltersButton: "Clear Filters",
  /** The placeholder MenuItem's text. Only rendered inside the open menu — a
   * closed select with no value displays a zero-width space, not this, so it
   * cannot be used to assert that a select has been reset. Verified live. */
  placeholders: {
    product: "Select Product",
    version: "Select Version",
    level: "Select Level",
  },
  /** Shown before a search has been run. */
  idleHint:
    "Select product, version, and update level range, then click Search to view updates.",
  /**
   * The results table a search renders (PendingUpdatesList), and the copy shown
   * instead when the range holds nothing.
   *
   * The table replaces a skeleton, so a caller has to wait for one of these two
   * states rather than reading straight after the response.
   */
  results: {
    headers: ["Update Level", "Update Type", "Details"],
    emptyMessage: "No update levels found for the selected criteria.",
    /** The Details column's control, one per row. */
    viewButton: "View",
  },
  /**
   * The update level details page
   * (`/projects/:id/updates/pending/level/:level`), opened by a row's View.
   *
   * Carries the searched product forward as query parameters — note
   * `productBaseVersion` here where the search used `pv`.
   */
  levelDetails: {
    pathSegment: "updates/pending/level",
    summaryLabels: ["Product Name", "Product Version", "Released Update Level"],
    /** Filters over the listed updates. */
    filterButtons: ["All", "Security", "Regular"],
    /** The selected filter button is MUI "contained"; the rest "outlined". */
    activeFilterClass: /MuiButton-contained/,
    /** Each update is a card headed "Update Number: N" with a type chip
     * ("Security" / "Regular"). */
    updateCardText: /Update Number:/,
    /** EmptyState when a filter leaves nothing — expected for a level with no
     * updates of that type. */
    emptyFilterMessage: (filter: string) =>
      `No ${filter === "All" ? "" : filter.toLowerCase() + " "}updates for this level.`,
    /** Each listed update shows its number and, when it has one, a description
     * section. The number is rendered inline as "Update Number: <n>". */
    updateNumberPrefix: "Update Number:",
    descriptionHeading: "Description",
    /** Returns to whatever opened this page — it navigates history back
     * (ROUTE_PREVIOUS_PAGE = -1) rather than to a fixed route. */
    backButton: "Back",
  },
  /**
   * The report download, offered beside Search once a search has produced
   * results.
   *
   * There is no intermediate dialog: the button builds the PDF in the browser
   * with jsPDF and saves it as
   * `Update-Summary-<product>-<version>-<start>-<end>.pdf`, which the browser
   * surfaces as a download. (`UpdateLevelsReportModal` exists in the codebase but
   * nothing renders it — only its unit test refers to it.)
   */
  report: {
    downloadButton: "Download Report",
    /** The label while the PDF is being produced; the button is disabled then. */
    generatingButton: "Generating...",
    fileName: (
      product: string,
      version: string,
      startLevel: string,
      endLevel: string,
    ) => `Update-Summary-${product}-${version}-${startLevel}-${endLevel}.pdf`,
  },
  /** Query parameters a search writes onto the URL (replace, not push). */
  urlParams: {
    product: "pn",
    version: "pv",
    startLevel: "sl",
    endLevel: "el",
  },
} as const;

/** The Novera chat, reached from Get Help once the assistant is enabled.
 *
 * Describing an issue starts a conversation: the page collects the text, runs it
 * past a PII check, then navigates to `/support/chat`. */
export const NOVERA_CHAT = {
  describeIssue: {
    pathSegment: "support/chat/describe-issue",
    heading: "What can we help you with?",
    /** The textarea's placeholder — an example issue, so it is matched on a
     * distinctive fragment rather than in full. */
    inputPlaceholder: /I'm experiencing API Gateway timeout issues/,
    submitButton: "Submit & Get Help",
    /** `CHAT_MAX_CHARS` — the cap `isMessageTooLong` measures against. */
    maxChars: 4000,
    /** Shown once the text is over the cap, quoting both numbers. */
    tooLongMessage: (length: number, max: number) =>
      `Message is too long (${length} characters). The maximum allowed is ${max} characters.`,
  },
  /** Where a submitted issue lands. */
  conversationPathSegment: "support/chat",
  /**
   * The conversation's own path, once the backend has created it.
   *
   * Submitting navigates to `/support/chat` straight away and the id lands ~1–3s
   * later (verified live). So matching the bare segment passes *before* the
   * conversation exists — and a test that then navigates away aborts its
   * creation, leaving no chat entry behind. The id is the signal that it is
   * real.
   */
  conversationIdPattern: new RegExp(`/support/chat/${RECORD_ID_PATTERN}$`),
  conversation: {
    /** Offered in two places on the chat page — beside the input and in the
     * escalation banner — both reading "Create Case", so a locator for it takes
     * the first. It carries the conversation into the case form as router state
     * rather than as a query parameter. */
    createCaseButton: "Create Case",
    /** Where it leads: the same form the case suite uses, on the chat route. */
    createCasePathSegment: "support/chat/create-case",
  },
  /**
   * The chat history list (`/support/conversations`), reached from the Support
   * Center's Chat History card.
   */
  history: {
    pathSegment: "support/conversations",
    searchPlaceholder: "Search chats by message, ID, or category...",
    /**
     * The two views the Chat History card's footer opens, and the heading each
     * renders. Only the "mine" one carries a query parameter — the unfiltered
     * view is the bare route.
     */
    views: {
      mine: {
        query: "createdByMe=true",
        title: "My Chat History",
        description: "Browse and search your conversation history with Novera",
      },
      all: {
        title: "All Chat History",
        description:
          "Browse and search your complete conversation history with Novera",
      },
    },
    /** Per-row action: "Resume" on an open conversation, "View" on a closed one
     * (ConversationListRowAction). */
    resumeButton: "Resume",
    viewButton: "View",
    /** AllConversationsList's empty state with no search or filter applied
     * (ALL_CONVERSATIONS_LIST_EMPTY_DEFAULT_MESSAGE). */
    emptyMessage: "No conversations yet.",
    /** ListResultsBar's count, with `entityLabel: "chat sessions"`. */
    resultsCountPattern: /Showing (\d+) of (\d+) chat sessions/,
    filtersButton: "Filters",
    clearFiltersButton: (activeCount: number) =>
      `Clear Filters (${activeCount})`,
    /** The one filter conversations offer
     * (ALL_CONVERSATIONS_FILTER_DEFINITIONS). Single-select, unlike the
     * announcements status filter — so choosing an option closes the menu. */
    stateFilter: {
      selectId: "state",
      label: "Status",
      /**
       * The list's first option, meaning "no filter".
       *
       * Choosing it on an unfiltered list is a no-op — no request is sent at all
       * — so a spec must pick a real state instead. Verified live, when this
       * option still read "All States": the options are that one, Close,
       * Abandoned, Converted, Open, Resolved, Active.
       * Note "Close" among them, the same wording the closed chip uses.
       */
      allOption: "All Statuses",
    },
    /** Sort controls, from the shared ListResultsBar. Both fields are
     * chronological, so the order labels read Newest/Oldest first throughout —
     * there is no ordinal field here. */
    sort: {
      fieldSelectId: "list-sort-field",
      orderSelectId: "list-sort-order",
      fields: {
        updatedOn: { label: "Updated on", value: "updatedOn" },
        createdOn: { label: "Created on", value: "createdOn" },
      },
      orders: {
        newestFirst: { label: "Newest first", value: "desc" },
        oldestFirst: { label: "Oldest first", value: "asc" },
      },
    },
    /** Also per row, and offered only while the conversation is resumable — the
     * same rule that decides Resume vs View, so a closed one has neither. */
    closeButton: "Close",
    /** State chips the rows carry. A closed conversation loses both Close and
     * Resume, and offers View instead.
     *
     * The closed chip reads "Close", not "Closed" — the same word as the button
     * that closes it (verified live), so it is only unambiguous once that button
     * is gone. */
    activeState: "Active",
    closedState: "Close",
    /**
     * The state a conversation reaches once a case has been raised from it.
     *
     * Terminal like Closed, so the row offers View rather than Resume
     * (`isConversationResumable`). Verified live: creating a case flips the row
     * straight from Active to Converted.
     */
    convertedState: "Converted",
    /**
     * Rows show the chat *number* — "CHAT000002814" — not the sysid the URL
     * carries, and the sysid appears nowhere in the list (verified live). Nor
     * does the conversation page show its number. So a conversation cannot be
     * looked up by the id it was created with; the search has to go by its
     * message, and the row is confirmed by where Resume lands.
     */
    numberPattern: /CHAT\d+/,
  },
  /**
   * Where Resume lands: the conversation detail page, not the chat route.
   *
   * `/support/conversations/{id}` rather than `/support/chat/{id}` — the list
   * hands the conversation to ConversationDetailsPage, which renders the same
   * ChatInput when the conversation is resumable, so a follow-up can be posted
   * from there.
   *
   * The message box only appears when the page is reached *through* the list:
   * the row passes a `conversationSummary` in router state and the page derives
   * the Resume action from it, so a direct visit to the same URL renders a
   * read-only view with no input. Verified live.
   */
  resumedConversationPattern: new RegExp(
    `/support/conversations/${RECORD_ID_PATTERN}$`,
  ),
  /** The message box on an open conversation. */
  message: {
    inputPlaceholder: "Type your message...",
    sendButton: "Send message",
  },
  /**
   * The conversation detail page's summary panel.
   *
   * Rendered whether or not the conversation is resumable — a closed one reaches
   * it through the row's View action, and shows the same fields without the
   * message box. Verified live.
   */
  session: {
    section: "Chat Session",
    statusLabel: "Status",
    chatNumberLabel: "Chat Number",
    startedLabel: "Started",
    messagesLabel: "Messages",
    createdByLabel: "Created by",
  },
  /** The confirmation behind a row's Close control. */
  closeDialog: {
    title: "Close this chat?",
    confirmButton: "Close chat",
    cancelButton: "Cancel",
  },
  /**
   * Shown on a resumed conversation that has no messages stored yet.
   *
   * A freshly created conversation is one of these: the question submitted on
   * describe-issue is kept as the conversation's own `initialMessage` — which is
   * what the history row displays — rather than as a message, so the detail page
   * legitimately reports none. Verified live.
   */
  noMessagesText: "No messages found for this conversation.",
  /**
   * The case form as it arrives from a conversation.
   *
   * Unlike the Get Help route — which passes `skipChat` and leaves the form
   * blank — this one arrives pre-populated from the chat: Deployment and Product
   * Version are auto-detected, the title and description are generated, and the
   * conversation is summarised alongside. Verified live.
   *
   * So the flow here is review-and-submit rather than fill-and-submit, and a spec
   * that selects the deployment finds no placeholder to match.
   */
  generatedCaseForm: {
    aiBadge: "AI Generated",
    autoDetectedHint: "Auto detected",
    titleHint: "Generated from chat",
    conversationSummarySection: "Conversation Summary",
    reviewHint:
      "Please review and edit the auto-populated information before submitting",
  },
} as const;

/** Engagements page (`/projects/:projectId/engagements`), reached from the side
 * nav. A detail page is the case detail page on the engagement route, so its
 * tabs and controls are the case ones. */
export const ENGAGEMENTS = {
  navItem: "Engagements",
  pathSegment: "engagements",
  searchPlaceholder: "Search engagements",
  /**
   * The three stat cards, and the list heading each one filters to.
   *
   * Clicking a card narrows the list in place — the title and subtitle change,
   * the URL does not — so the heading is the only evidence the filter applied.
   */
  statCards: [
    {
      label: "Outstanding Engagements",
      title: "Outstanding Engagements",
      subtitle: "Active engagements without closed state",
    },
    {
      label: "Completed",
      title: "Completed Engagements",
      subtitle: "Engagements in closed state",
    },
    {
      label: "On Hold",
      title: "On Hold Engagements",
      subtitle: "Engagements awaiting info or action",
    },
  ],
  /**
   * There is no list heading until a card is chosen.
   *
   * EngagementsPage renders either the stat cards *or* a title, never both:
   * `showSimplifiedView` is false until a stat filter is applied, and the title
   * comes from the active stat key — which starts undefined. So a freshly opened
   * page shows three cards and no heading, and choosing a card replaces the cards
   * with the heading.
   */
  noHeadingUntilFiltered: true,
  /** Sort controls, from the shared ListResultsBar. Status is ordinal, so its
   * order labels read Descending/Ascending rather than Newest/Oldest first. */
  /** List pagination (MUI TablePagination via ListPagination): 10 per page by
   * default (ENGAGEMENTS_PAGE_SIZE), hidden entirely when everything fits. */
  pagination: {
    pageSize: 10,
    rowsPerPageOptions: [5, 10, 25, 50],
    rowsPerPageLabel: /Rows per page/,
    nextPageButton: "Go to next page",
    previousPageButton: "Go to previous page",
    displayedRowsPattern: /(\d+)[–-](\d+) of (\d+)/,
  },
  /** Export menu (CaseListCsvExportButton, filenamePrefix "engagements"). */
  exportFilenamePattern: (extension: string): RegExp =>
    new RegExp(`^engagements.*-\\d{4}-\\d{2}-\\d{2}\\.${extension}$`),
  sort: {
    fieldSelectId: "list-sort-field",
    orderSelectId: "list-sort-order",
    fields: {
      updatedOn: { label: "Updated on", value: "updatedOn" },
      createdOn: { label: "Created on", value: "createdOn" },
      status: { label: "Status", value: "state" },
    },
    orders: {
      newestFirst: { label: "Newest first", value: "desc" },
      oldestFirst: { label: "Oldest first", value: "asc" },
    },
  },
  /**
   * The listing page's Back control, and the one on an engagement's detail page —
   * both read "Back".
   *
   * On the listing it only renders once a stat card has been chosen (or the page
   * was opened with a `returnTo`), and in the stat-filter case it does not
   * navigate: `clearStatFilter()` drops the filter and the page returns to the
   * cards. On a detail page it goes back to the list.
   */
  backButton: "Back",
  filtersButton: "Filters",
  clearFiltersButton: (activeCount: number) => `Clear Filters (${activeCount})`,
  /**
   * The Engagement Type filter, inside the Filters panel.
   *
   * Its options ARE the engagement-type breakdown: `engagementTypeOptions`
   * builds them from `stats.engagementTypeCount`, keeping only the five display
   * names (DISPLAY_NAMES in useEngagementsPageState) in that order, and omitting
   * any the project has none of. So which options appear is project data — a
   * test must read them rather than assume all five.
   *
   * ⚠️ One option can stand for SEVERAL backend ids: types sharing a display
   * name are grouped and their ids comma-joined into the option's value, which
   * the request then splits back out into `engagementTypeKeys`.
   */
  engagementType: {
    /** `InputLabel` for the select; also its accessible name, and the
     * accessible name of the listbox it opens. */
    label: "Engagement Type",
    /** Multi-select, so options are checkboxes and the menu stays open. */
    multiple: true,
    /**
     * ⚠️ Do NOT assert the offered entries against a fixed list.
     *
     * This repo's `engagementTypeOptions` keeps only its display names
     * (Consultancy, Onboarding, Migration, Follow Up and, since it was added
     * to DISPLAY_NAMES, New Feature Improvement) and drops anything unmapped.
     * The DEPLOYED build offered "New Feature Improvement" before the repo
     * did (verified live 2026-10-08) — source and deployment drift, as they
     * also do in the Time Tracking date labels.
     *
     * So which entries appear is both project data and build-dependent. Tests
     * read them and act on what is offered.
     */
  },
  /** Row number, matched within the card's whole text — engagements are cases
   * underneath, so rows carry a "CS" number. Unanchored, since `hasText` sees the
   * card's concatenated text. */
  numberPattern: /CS\d+/,
  /** The Details tab's engagement-specific sections and fields. */
  details: {
    overviewSection: "Engagement Overview",
    overviewLabels: [
      "Engagement ID",
      "Sequence ID",
      "Status",
      "Engagement Type",
      "Created by",
      "Created Date",
      "Last Updated",
    ],
    customerSection: "Customer Information",
    customerLabels: ["Organization", "Project"],
  },
} as const;

/** Announcements list (`/projects/:projectId/announcements`), reached from the
 * side nav. Announcements are cases underneath, so their rows carry a "CS"
 * number and the detail page reuses the case header. */
/** The announcement detail page (`/projects/:projectId/announcements/:id`). */
export const ANNOUNCEMENT_DETAIL = {
  /** Rendered in place of the header when the id resolves to nothing — a
   * deleted or unpublished announcement, or one belonging to another project.
   * See ANNOUNCEMENT_DETAILS_ERROR in announcementsConstants.ts. */
  notFoundMessage: "Could not load announcement details.",
} as const;

export const ANNOUNCEMENTS_LIST = {
  navItem: "Announcements",
  pathSegment: "announcements",
  title: "Announcements",
  description: "View and manage announcements for your project",
  searchPlaceholder: "Search announcements...",
  /** ListResultsBar with `entityLabel: "announcements"`. */
  resultsCountPattern: /Showing (\d+) of (\d+) announcements/,
  emptyMessage: "No announcements yet.",
  /** Row number, matched within the card's whole text — so unanchored, for the
   * same reason the change-request pattern is. */
  numberPattern: /CS\d+/,
  /** Opens the filter panel; becomes "Clear Filters (n)" once one is applied. */
  /**
   * The listing page's Back control, and the one on an engagement's detail page —
   * both read "Back".
   *
   * On the listing it only renders once a stat card has been chosen (or the page
   * was opened with a `returnTo`), and in the stat-filter case it does not
   * navigate: `clearStatFilter()` drops the filter and the page returns to the
   * cards. On a detail page it goes back to the list.
   */
  backButton: "Back",
  filtersButton: "Filters",
  clearFiltersButton: (activeCount: number) => `Clear Filters (${activeCount})`,
  /** The only filter announcements offer (ANNOUNCEMENT_FILTER_DEFINITIONS), and
   * it is multi-select. Its element id comes from the definition's `id`, its
   * label from `deriveFilterLabels`. */
  statusFilter: {
    selectId: "status",
    label: "Status",
  },
  /** Sort controls, from the shared ListResultsBar. The order labels depend on
   * the field: a chronological sort reads "Newest first"/"Oldest first", an
   * ordinal one "Descending"/"Ascending" — Updated date is chronological, Status
   * is ordinal. */
  sort: {
    fieldSelectId: "list-sort-field",
    orderSelectId: "list-sort-order",
    fields: {
      updatedDate: { label: "Updated date", value: "updatedOn" },
      status: { label: "Status", value: "state" },
    },
    orders: {
      chronologicalDesc: { label: "Newest first", value: "desc" },
      chronologicalAsc: { label: "Oldest first", value: "asc" },
      ordinalDesc: { label: "Descending", value: "desc" },
      ordinalAsc: { label: "Ascending", value: "asc" },
    },
  },
  /** ListPagination is given no explicit page sizes here, so it uses its own
   * defaults; the list starts at ANNOUNCEMENTS_PAGE_SIZE. */
  defaultRowsPerPage: 10,
  rowsPerPageOptions: [5, 10, 25, 50],
} as const;

/** Change requests list (`/projects/:projectId/operations/change-requests`),
 * reached from the Operations hub or the dashboard's operations donut.
 *
 * The title depends on router *state* rather than the URL — `outstandingOnly`,
 * `actionRequired` and `scheduledOnly` all land on this same path — so a direct
 * navigation always gets the unfiltered "All Change Requests" view. */
export const CHANGE_REQUESTS_LIST = {
  pathSegment: "operations/change-requests",
  titles: {
    all: "All Change Requests",
    outstanding: "Outstanding Change Requests",
    actionRequired: "Action Required Change Requests",
    scheduled: "Upcoming Change Requests",
  },
  descriptions: {
    outstanding: "Manage and track outstanding change requests",
    scheduled: "Upcoming scheduled change requests",
  },
  /** The list/calendar switch (CHANGE_REQUESTS_VIEW_TABS_CONFIG), rendered by
   * TabBar as `role="tab"` with `aria-selected`. */
  viewTabs: {
    list: "List View",
    calendar: "Calendar View",
  },
  /** The Operations hub's footer button that opens this list. */
  hubViewAllButton: "View all change requests",
  /** Shown when the list has nothing to show — the second only once a search or
   * filter has been applied. */
  emptyMessage: "No change requests yet.",
  emptyRefinedMessage:
    "No change requests found. Try adjusting your filters or search query.",
  /**
   * A change request's number, as the row and the detail header render it.
   *
   * Deliberately unanchored: it is used with `hasText` to pick rows out, and a
   * row's text is the whole card — "Medium Add/Remove Certificates CHG0038759
   * Scheduled | SR: CS0441440 …" — so an anchored pattern matches nothing and the
   * list reads as empty.
   */
  numberPattern: /CHG\d+/,
} as const;

/** A change request's detail page
 * (`/projects/:projectId/operations/change-requests/:changeRequestId`), as a
 * customer sees it while the change waits on them (Customer Approval / Customer
 * Review).
 *
 * Every string here is the page's own copy (ChangeRequestDetailsPage,
 * ChangeRequestRejectConfirmDialog, ProposeNewImplementationTimeModal and the
 * helpers in features/operations/utils), kept in one place so a rewording is one
 * edit. The answer buttons carry no test id: they are told apart by name. */
export const CHANGE_REQUEST_DETAILS = {
  /** The answer buttons. Customer Approval offers the first three, Customer
   * Review the last two (it has no Propose New Time). */
  buttons: {
    approve: "Approve",
    reject: "Reject",
    proposeNewTime: "Propose New Time",
    successful: "Successful",
    unsuccessful: "Unsuccessful",
  },
  /** The lifecycle panel's stage names, as the page prints them. */
  stages: {
    new: "New",
    assess: "Assess",
    authorize: "Authorize",
    customerApproval: "Customer Approval",
    scheduled: "Scheduled",
    implement: "Implement",
    review: "Review",
    customerReview: "Customer Review",
    rollback: "Rollback",
    closed: "Closed",
    canceled: "Canceled",
  },
  /** The page's own marker for the stage the change is in. */
  currentMarker: "Current",
  /** The banners that answer a click (role "alert"). */
  banners: {
    approved: "Change request approved. It is now scheduled.",
    rejected: "Change request rejected. It has been canceled.",
    markedSuccessful: "Change request marked as successful. It is now closed.",
    markedUnsuccessful:
      "Change request marked as unsuccessful. It is now in rollback.",
    /** HTTP 409 on an answer: somebody answered first, or nothing is asked any more. */
    alreadyAnswered:
      "This request was already answered or is no longer waiting for your answer.",
    /** The toast after a proposal (the same for every change type: there is no CAB round trip). */
    proposed:
      "New time proposed. Choreo Labs will accept it or suggest a different time, and the answer will appear on this page.",
    /** HTTP 409 on an answer: the schedule moved while the page was open. */
    scheduleChanged:
      "The schedule of this change request changed after you opened it. Review the updated schedule, then answer again.",
  },
  /** What the page says around the answer buttons. */
  notes: {
    /** Customer Review's question, which also names its two buttons' group. */
    reviewPrompt: "This change has been implemented. Was it successful?",
    /** The group of Customer Approval's three buttons. */
    approvalGroup: "Answer this change request",
    /** Beside a Propose New Time that is switched off because WSO2 holds the change. */
    onHold:
      "Choreo Labs has this change request on hold, so a new time cannot be proposed right now. You can still approve or reject it.",
    /**
     * Kept on the page for a proposal made BEFORE proposals waited in Customer Approval (the change went back to
     * Authorize for a fresh CAB approval and finishes through it): a new proposal never shows it.
     */
    internalReview:
      "Choreo Labs is reviewing this change request internally. You will be asked to approve the schedule once it is confirmed.",
    /** Kept on the page (not a five-second toast) while a proposed time waits for WSO2: the id of the status note. */
    waitingNoteId: "cr-proposal-waiting-note",
    /** ...in the proposer's own words, or neutrally for a colleague's / an unrecorded proposer. */
    waitingOwn: "Waiting for Choreo Labs to respond to your proposed time",
    waitingOther: "was proposed for this change request and is waiting for Choreo Labs' response",
    /** Said to a customer who can still answer: Approve approves the CURRENT schedule. */
    approvingNow: "Approving now approves the current schedule",
    /** WSO2 did not accept the proposed time (it asked for another or kept its own): the id of the note. */
    notAcceptedNoteId: "cr-proposal-not-accepted-note",
    notAccepted: "Choreo Labs did not accept the proposed time",
    /** ...says "current", never "new": a decline leaves the window as it was. */
    notAcceptedBelow: "The current planned window is shown below: approve it, reject it, or propose another start.",
    /** Under the planned start while a proposal waits (id), and the note once WSO2 accepted it (id). */
    windowProposedStartId: "cr-window-proposed-start",
    windowAcceptedId: "cr-window-proposal-accepted",
    windowAccepted: "Choreo Labs accepted the proposed start",
    /** Beside a Propose New Time that is off because the change has no window to move. */
    noWindow:
      "This change request has no planned time yet, so a new time cannot be proposed for it. You can still approve or reject it.",
  },
  /** What the lifecycle panel says under the Customer Approval step while a proposed time is in play. */
  stageCaptions: {
    customerApproval: "Customer approval received",
    waitingOwn: "Waiting for Choreo Labs to respond to your proposed time",
    waitingOther: "A proposed time is waiting for Choreo Labs' response",
    accepted: "Proposed time accepted by Choreo Labs",
  },
  /** The window card's title: a plan until the change is scheduled. */
  windowCard: {
    planned: "Planned Maintenance Window",
    scheduled: "Scheduled Maintenance Window",
  },
  /** The confirmation before the answers that cannot be taken back. */
  rejectConfirm: {
    approvalTitle: "Reject this change request?",
    approvalMessage: "Rejecting cancels this change request.",
    approvalHint:
      "If you only need a different time, go back and use Propose New Time instead.",
    /** What the hint says instead while WSO2 has the change on hold (Propose New Time is off). */
    approvalHintOnHold:
      "A new time cannot be proposed right now because Choreo Labs has this change request on hold.",
    approvalConfirm: "Reject change request",
    reviewTitle: "Mark this change as unsuccessful?",
    reviewMessage: "Marking it unsuccessful sends the change into rollback.",
    reviewConfirm: "Mark unsuccessful",
    goBack: "Go back",
  },
  /** Propose New Implementation Time dialog. */
  propose: {
    title: "Propose New Implementation Time",
    startLabel: "Proposed start",
    /** Read-only: a proposal moves the START and keeps the planned length, so the end is shown, never typed. */
    endLabel: "Proposed end",
    submit: "Submit Proposal",
    cancel: "Cancel",
    /** The same for every change type (no CAB round trip, no second approval is promised). */
    notice:
      "You are proposing a new start time, not approving one. Choreo Labs will either accept it or suggest a different time.",
    lengthStaysTheSame: "stays the same",
    errors: {
      startRequired: "Enter the proposed start date and time.",
      startPast: "The proposed start must be in the future.",
      /** The start equals the planned start (the backend refuses it too). */
      unchanged: "This is the same as the current schedule. Choose a different start.",
      /** The start equals the time that already waits for WSO2 (the backend refuses it too). */
      alreadyProposed:
        "That time is already proposed and is waiting for Choreo Labs' response. Choose a different start.",
      /** HTTP 409 on a proposal: nothing to move, the change has no planned window. */
      noWindow: "This change request has no planned time yet, so a new time cannot be proposed for it.",
      /** HTTP 409 on a proposal: WSO2 has the change on hold (an answer is still taken). */
      onHold:
        "This change request is on hold, so a new time cannot be proposed right now.",
    },
  },
} as const;

/** MUI TablePagination's default labels.
 *
 * Every paginated list in the portal renders the same control, so the strings
 * are identical — the dashboard's cases table records its own copy under
 * `DASHBOARD.casesTable.pagination` because it also pins that table's page
 * sizes. */
export const MUI_PAGINATION = {
  rowsPerPageLabel: "Rows per page:",
  nextPageButton: "Go to next page",
  previousPageButton: "Go to previous page",
  /** "1–10 of 87". The separator is an en dash; a hyphen is accepted too so a
   * locale or MUI change does not break the match. */
  displayedRowsPattern: /(\d+)[–-](\d+) of (\d+)/,
} as const;

/** The deployments list on the Deployments tab. */
export const DEPLOYMENTS_LIST = {
  /** `rowsPerPage` starts at 10 in ProjectDeployments. */
  defaultRowsPerPage: 10,
  /** The page sizes ListPagination is given here — fewer than its own default
   * set, which includes 50. */
  rowsPerPageOptions: [5, 10, 25],
  /** Shown in place of the list when a project has no deployments. */
  emptyMessage: "It seems there are no deployments associated with this project.",
} as const;

/** Edit Deployment modal, opened from a deployment card's toolbar.
 *
 * The toolbar control is per card but its accessible name is not — every card
 * offers an identically named "Edit deployment" — so it has to be reached
 * through the card it belongs to. */
export const EDIT_DEPLOYMENT = {
  openButton: "Edit deployment",
  dialogTitle: "Edit Deployment",
  dialogDescription: "Update deployment name, type, and description.",
  submitButton: "Update",
  cancelButton: "Cancel",
  ids: {
    name: "#edit-deployment-name",
    type: "#edit-deployment-type",
    description: "#edit-deployment-description",
  },
} as const;

/** Delete-deployment confirmation, opened from a deployment card's toolbar.
 *
 * "Delete" is a deactivation, not a removal: confirming PATCHes
 * `{ active: false }` to the same endpoint the edit modal uses, and the
 * deployment drops out of the list. Like the edit control, the toolbar button is
 * named identically on every card, so it has to be reached through its card. */
export const DELETE_DEPLOYMENT = {
  openButton: "Delete deployment",
  dialogTitle: "Confirm Action",
  confirmButton: "Confirm",
  goBackButton: "Go Back",
  /** The dialog names the deployment it is about, which is what tells the right
   * card's dialog from another's. */
  confirmMessage: (name: string) =>
    `Are you sure you want to delete the deployment "${name}"? This action cannot be undone.`,
} as const;

/** Add WSO2 Product modal, opened from an expanded deployment on the
 * Deployments tab.
 *
 * The deployment cards are MUI Accordions with `unmountOnExit`, so the Add
 * Product button does not exist until the card is expanded. Like the Add
 * Deployment modal, the fields carry real ids. */
export const ADD_PRODUCT = {
  openButton: "Add Product",
  dialogTitle: "Add WSO2 Product",
  dialogDescription: "Add a WSO2 product to this deployment environment.",
  /** The modal's confirm control repeats the name of the button that opened it,
   * so it must be scoped to the dialog. */
  submitButton: "Add Product",
  cancelButton: "Cancel",
  ids: {
    productName: "#product-name",
    version: "#product-version",
    cores: "#product-cores",
    tps: "#product-tps",
    description: "#product-description",
  },
  labels: {
    productName: "Product Name *",
    version: "Version *",
    cores: "Core Count",
    tps: "TPS (Transactions Per Second)",
    description: "Description",
  },
  /** Each listed product carries a per-row edit control whose accessible name
   * embeds the product's label — the reliable marker that it is listed, since
   * the row's own text has no id or test id. */
  rowEditButton: (productLabel: string) => `Edit ${productLabel}`,
} as const;

/** Delete-product confirmation, opened from a listed product's delete control.
 *
 * Like deleting a deployment, this is a deactivation: confirming PATCHes
 * `{ active: false }` to the same endpoint the Manage Product modal saves
 * through, and the product drops out of the list. */
export const DELETE_PRODUCT = {
  /** The row control carries the product's label, unlike the deployment
   * toolbar's, so it needs no scoping to a card. */
  openButton: (productLabel: string) => `Delete ${productLabel}`,
  dialogTitle: "Confirm Action",
  confirmButton: "Confirm",
  goBackButton: "Go Back",
  /** The dialog names the product with its version — "WSO2 API Manager (4.4.0)"
   * — which is what tells the right product's dialog from another's. */
  confirmMessage: (productLabel: string, version: string) =>
    `Are you sure you want to delete "${productLabel} (${version})"? This action cannot be undone.`,
} as const;

/** Manage Product modal, opened from a listed product's edit control.
 *
 * Two tabs over one record: Product Details saves through "Save Changes", which
 * closes the modal, while Update History saves through "Add Update" in the same
 * footer. Both go to `PATCH /deployments/{id}/products/{id}`, but the update
 * save sends only `{ updates }` — it does not carry a pending description edit,
 * so the two have to be saved separately. */
export const MANAGE_PRODUCT = {
  dialogTitle: "Manage Product",
  dialogDescription: "Update product details and manage update history",
  tabs: {
    details: "Product Details",
    history: "Update History",
  },
  ids: {
    description: "#manage-product-description",
    cores: "#manage-product-cores",
    tps: "#manage-product-tps",
    /** Add New Update section, on the Update History tab. */
    updateLevel: "#new-update-level",
    appliedOn: "#new-applied-on",
    updateDescription: "#new-update-description",
  },
  /** Per-entry controls on the Update History tab. The level is rendered with a
   * "U" prefix — "U12" — in both the row's controls and the current-level
   * readout. */
  updateRow: {
    editButton: (level: string) => `Edit update U${level}`,
    deleteButton: (level: string) => `Delete update U${level}`,
    /** The inline edit form's fields carry no ids, but their labels differ from
     * the Add New Update section's — "Update Level" vs "Update Level *",
     * "Date" vs "Applied On *", "Description" vs "Description (Optional)" — so
     * an exact label match tells them apart. */
    levelLabel: "Update Level",
    dateLabel: "Date",
    descriptionLabel: "Description",
    saveButton: "Save",
    cancelButton: "Cancel",
  },
  /** Readout above the Add New Update section. */
  currentLevelLabel: "Current Update Level:",
  currentLevelValue: (level: string) => `U${level}`,
  /** Footer controls. Which of the two save buttons renders depends on the tab.
   * The Update History tab has an in-tab Add Update button too, but only when it
   * manages its own form — inside this modal it does not, so there is exactly
   * one. */
  saveButton: "Save Changes",
  addUpdateButton: "Add Update",
  closeButton: "Close",
  updateAddedMessage: "Update history entry added successfully.",
} as const;

/** Get Help dropdown menu items (the arrow half of the split button). */
export const GET_HELP_MENU = {
  trigger: "More help options",
  items: {
    issue: "Issue",
    serviceRequest: "Service Request",
    securityReport: "Security Report",
  },
} as const;

/** Create-service-request form
 * (`/projects/:projectId/support/service-requests/create`).
 *
 * Deployment and Product reuse the same controls as the case form. The Request
 * Details fields below are rendered from the selected catalog item's ServiceNow
 * variables (VariableFormFields.tsx), so they have no stable ids and no
 * `<label for>` — see ServiceRequestCreatePage for how they are addressed. */
export const CREATE_SERVICE_REQUEST = {
  heading: "New Service Request",
  requestTypeHeading: "Select Request Type",
  detailsHeading: "Request Details",
  submitButton: "Create Service Request",
  successMessage: /Service request .*created successfully/,
  /** URL segment a created service request's detail page carries. */
  detailPathSegment: "service-requests",
  testIds: {
    /** The shared rich-text Editor hardcodes this id, so the description field
     * carries the same test id here as on the case form. */
    description: "case-description-editor",
  },
} as const;

/** Create-security-report form
 * (`/projects/:projectId/support/security-report/create`).
 *
 * Rendered by the same CreateCasePage as a normal case, with `isSecurityReport`
 * derived from the path. That flag hides Issue Type and Severity, adds the
 * attachment section, and forces skipChat — so unlike the case form, this route
 * can be opened directly by URL. */
export const CREATE_SECURITY_REPORT = {
  submitButton: "Submit Security Report",
  attachSectionLabel: "Attach Security Report",
  /** The dropzone that opens the upload modal. */
  uploadDropzone: "Upload files",
  /** Shown when submitting with no attachment. */
  missingAttachmentError:
    "Please attach at least one security report file.",
  /** The shared UploadAttachmentModal, opened by the dropzone. Its confirm
   * button reads "Add" (not "Upload") because CreateCasePage passes `onSelect`,
   * so the file is held locally until the report itself is submitted. */
  uploadModal: {
    title: "Upload Attachment",
    confirmButton: "Add",
    nameField: "Attachment name",
  },
} as const;

/** The Documents section inside a deployment card (DeploymentDocumentList),
 * on Project Details → Deployments.
 *
 * It reuses the case-attachment upload modal, but NOT its wording: in
 * deployment mode the dialog is titled "Add Document" rather than "Upload
 * Attachment" (UploadAttachmentModal branches on `deploymentId`), so the
 * CASE_ATTACHMENTS constants do not apply here.
 *
 * Documents POST to `/deployments/{id}/attachments` and CAN be deleted, so a
 * spec that uploads one is able to clean up after itself — unlike cases. */
export const DEPLOYMENT_DOCUMENTS = {
  /** Section heading; the count renders beside it as "(N)". */
  section: "Documents",
  /** Opens the upload dialog. */
  uploadButton: "Upload",
  emptyMessage: "No documents uploaded",
  uploadModal: {
    /** "Add Document" in deployment mode — see above. */
    title: "Add Document",
    chooseFileButton: "Choose file",
    /** Reads "Upload"; the "Add" variant only appears when the caller passes
     * `onSelect` to hold the file locally, which this section does not. */
    confirmButton: "Upload",
    /** While the POST is in flight. */
    busyButton: "Uploading",
    /** "Document name" here, not the case tab's "Attachment name" —
     * UploadAttachmentModal branches this label on `deploymentId` exactly as it
     * does the dialog title. Verified live. */
    nameField: "Document name",
    /** Optional, and the only field unique to this mode. */
    descriptionField: "Description (optional)",
  },
  deleteModal: {
    confirmButton: "Confirm",
  },
} as const;

/**
 * The header search bar (`SearchBar.tsx`) — present on every project-scoped
 * page, including the dashboard.
 *
 * Project-SCOPED despite its global placement: it searches the cases and change
 * requests of the currently selected project only, so a query has to be run from
 * inside a project. With no project (the project hub) the dropdown says "Select
 * a project to search." instead of searching.
 *
 * Results are two card types in one list — cases and change requests — and the
 * destination depends on the record's own type label, not on the search. See
 * `getCaseSearchResultPath`.
 */
/**
 * The header project switcher (`ProjectSwitcher.tsx`).
 *
 * Selecting a project navigates to that project's dashboard, which is what
 * scopes the header search bar — so anything that searches has to establish the
 * project through here (or by landing on a project URL) first.
 *
 * The trigger is a `Paper` with an `onClick`, carrying no role, test id or
 * accessible name — it is identified by the project name it displays, which is
 * why callers pass the name in.
 */
export const PROJECT_SWITCHER = {
  /** Shown by the trigger until the projects query resolves the current one. */
  unselectedLabel: "Select Project",
  /** The in-dropdown filter. Rendered ONLY when the account has more than
   * PROJECT_HUB_MIN_PROJECTS_FOR_SEARCH (5) projects, so callers must treat it
   * as optional rather than wait for it. */
  searchPlaceholder: "Search projects...",
} as const;

export const GLOBAL_SEARCH = {
  /** ⚠️ On the MUI TextField ROOT, not the `<input>` — descend to the inner
   * `input` before typing. */
  inputTestId: "header-search-input",
  dropdownTestId: "header-search-dropdown",
  placeholder: "What are you looking for?",
  /** Query text is debounced before the request is issued
   * (SEARCH_DEBOUNCE_MS). Anything waiting on results has to outlast this. */
  debounceMs: 300,
  /** The dropdown's four mutually exclusive non-result states. Asserted against
   * rather than merely waited out: an empty dropdown and a failed one look
   * alike to a locator that only counts cards. */
  emptyStates: {
    noResults: "No results found. Try adjusting your search query.",
    error: "Failed to load search results.",
    prompt: "Type to search cases and change requests...",
    noProject: "Select a project to search.",
  },
} as const;

/**
 * Time Tracking tab of the project details page (`ProjectTimeTracking.tsx`).
 *
 * Permission-gated on `hasTimeLogs`, so the tab is absent — not disabled — for a
 * project without it; specs must skip rather than fail when it does not render.
 *
 * The date range APPLIES AS IT CHANGES. There is no Search or Apply button: each
 * picker's onChange resets the page to 1 and refetches, so "search" is the
 * refetch, and anything asserting on results has to wait for the new response
 * rather than for a click.
 */
export const TIME_TRACKING = {
  dateFilter: {
    /** Labels the row. The portal calls the range "Time Range"; it filters on
     * the case CREATED date downstream. */
    label: "Time Range:",
    /** Accessible names of the two pickers AS RENDERED — "From"/"To", not the
     * "Start date"/"End date" aria-labels in this repo's TimeCardsDateFilter.
     * The deployed build differs from the source tree here; these are the live
     * values.
     *
     * ⚠️ MUI X v8+ renders these with the accessible field DOM structure — a
     * group of per-section spinbuttons, NOT a plain `<input>` — so they are
     * typed into, never `fill()`ed. */
    startField: "From",
    endField: "To",
    /** Rendered only while a range is set, so its ABSENCE is how a cleared
     * filter is asserted.
     *
     * ⚠️ Three buttons answer to the name "Clear": each picker carries a
     * `clearable` icon button titled "Clear", and only the filter row's own is
     * a text button. Disambiguated by TEXT CONTENT — the icon buttons have
     * none. */
    clearButton: "Clear",
  },
  /** "Showing {n} of {total} time cards" — the count of rendered cards and the
   * unpaginated total. The only place either number is stated. */
  summaryPattern: /Showing\s+(\d+)\s+of\s+(\d+)\s+time cards/,
  emptyMessage: "No time logs available.",
  errorMessage: "Error loading time tracking details. Please try again later.",
  /** Each card chips its case number. Matched on shape, as the card carries no
   * test id and no other element holds a bare case number. */
  caseNumberPattern: /^CS\d+$/,
  export: {
    button: "Export",
    /** Shown while the file is being built; the control is disabled meanwhile. */
    busyButton: "Exporting...",
    csvItem: "Export to CSV",
    pdfItem: "Export to PDF",
    /** `<project-name-slug>-time-cards-YYYY-MM-DD.<ext>` — see `buildFilename`
     * in timeCardsCsvExport.ts. The prefix is the project name lowercased with
     * whitespace runs collapsed to hyphens, so it is not matched literally. */
    filenamePattern: (extension: string): RegExp =>
      new RegExp(`-time-cards-\\d{4}-\\d{2}-\\d{2}\\.${extension}$`),
  },
} as const;

/** Security Center (`/projects/:projectId/security-center`), whose default tab is
 * the Security Report Analysis list. */
export const SECURITY_CENTER = {
  pathSegment: "security-center",
  /** The two stat cards above the tabs (SECURITY_STAT_CONFIGS). Clicking one
   * filters the Security Report Analysis list in place — the URL does not
   * change — and swaps the cards and tabs for a Back button and this heading. */
  statCards: [
    {
      label: "Outstanding Security Reports",
      title: "Outstanding Security Reports",
      subtitle: "Security reports without closed state",
      closed: false,
    },
    {
      label: "Resolved Security Reports (Last 30d)",
      title: "Resolved Security Reports (Last 30d)",
      subtitle: "Security reports in closed state",
      closed: true,
    },
  ],
  statBackButton: "Back",
  /** The Security Report Analysis section (SecurityReportAnalysis.tsx). Its
   * list searches via POST /projects/{id}/cases/search with caseTypes
   * ["security_report_analysis"]. */
  reportAnalysis: {
    title: "Security Report Analysis",
    subtitle: "Security vulnerability reports uploaded for analysis",
    viewTabs: ["My Reports", "All Reports"],
    caseType: "security_report_analysis",
    filtersButton: "Filters",
    clearFiltersButton: /^Clear Filters/,
    /** The only filter: a multi-select of case states (`#status`). */
    statusFilterId: "status",
    /** Client-side pagination over the fully-fetched list
     * (SECURITY_REPORT_ANALYSIS_PAGE_SIZE), via MUI TablePagination. */
    pageSize: 10,
    nextPageButton: "Go to next page",
    previousPageButton: "Go to previous page",
    displayedRowsPattern: /(\d+)[–-](\d+) of (\d+)/,
    sort: {
      fieldSelectId: "list-sort-field",
      orderSelectId: "list-sort-order",
      fields: [
        { value: "updatedOn", label: "Updated date", ordinal: false },
        { value: "createdOn", label: "Created date", ordinal: false },
        { value: "state", label: "Status", ordinal: true },
      ],
      /** Order labels depend on the field kind (ListResultsBar). */
      orders: {
        chronological: { desc: "Newest first", asc: "Oldest first" },
        ordinal: { desc: "Descending", asc: "Ascending" },
      },
    },
  },
  /** A report analysis opens at this segment under security-center. */
  reportAnalysisSegment: "security-report-analysis",
  /** Tabs on a report analysis's detail view (CaseDetailsContent hides Calls,
   * Knowledge Base and Escalation for isSecurityReportAnalysis). Labels may
   * carry a count — "Attachments (2)" — so these match the prefix. */
  reportDetailTabs: {
    shown: [/^Activity\b/, /^Details\b/, /^Attachments\b/],
    hidden: [/^Calls\b/, /^Knowledge Base\b/, /^Escalation\b/],
  },
  /** The list search covers case number, title AND description — which is what
   * lets a report be found by its stable description rather than by its
   * date-stamped generated title. */
  searchPlaceholder: /Search reports/,
  emptyMessage: "No reports found.",
  navItem: "Security Center",
  tabs: {
    securityReportAnalysis: "Security Report Analysis",
    componentAnalysis: "Component Analysis",
  },
  /** The Component Analysis tab (ProductVulnerabilitiesTable).
   *
   * Its search, filters and pagination are all SERVER-side: every search text,
   * filter or page change issues its own POST /products/vulnerabilities/search
   * for one page (at most 50 rows) and the pager's total is the response's
   * `totalRecords`. Wait for that response after each change; a count read
   * straight after typing is a count of the previous result.
   *
   * The tab is permission-gated on `hasComponentAnalysis`, and is selected via
   * a `?tab=` query param rather than local state. */
  componentAnalysis: {
    tabId: "components",
    title: "Component Analysis",
    /** The server matches cveId, componentName OR vulnerabilityId. */
    searchPlaceholder: "Search CVE or component",
    /** Path of the search request every search, filter and page change issues. */
    searchPathPattern: /\/products\/vulnerabilities\/search$/,
    emptyMessage: "No vulnerabilities found.",
    filtersButton: "Filters",
    clearFiltersButton: "Clear Filters",
    filters: {
      severityLabel: "Severity",
      /** The no-filter option in each select — excluded when picking a real
       * value, the same trap as the chat history's "All Statuses". */
      severityAllOption: "All Severity",
      productLabel: "Product",
      productPlaceholder: "Select a Product",
      productAllOption: "All Products",
      productVersionLabel: "Product Version",
      productVersionPlaceholder: "Select a Product Version",
      productVersionAllOption: "All Versions",
    },
    /** On a vulnerability's details page: the "NVD" link, opening
     * https://nvd.nist.gov/vuln/detail/<CVE> in a new tab. */
    nvdLinkLabel: "NVD",
    nvdUrlPattern: /^https:\/\/nvd\.nist\.gov\/vuln\/detail\/CVE-\d{4}-\d+$/,
    /** Rows are keyed by CVE, e.g. "CVE-2024-1234". */
    cvePattern: /CVE-\d{4}-\d+/,
  },
} as const;

/** The comment box on a case's Activity tab (ActivityCommentInput). */
export const CASE_COMMENT_INPUT = {
  /** Placeholder of the rich-text editor. */
  placeholder: "Write a comment...",
  /** The send control's accessible name — it carries an aria-label as well as a
   * matching tooltip. */
  sendButton: "Send comment",
} as const;

/** The case detail page's Details tab (CaseDetailsDetailsPanel).
 *
 * Every label below is copied verbatim from the component — including
 * "Production Version", which really is spelt that way. The overview ID label is
 * dynamic ("Case ID" for a case, "Service Request Overview" / "Security Report
 * Analysis ID" / "Engagement ID" for the other kinds), so only the case value
 * appears here. */
export const CASE_DETAILS_PANEL = {
  tab: "Details",
  sections: {
    caseOverview: "Case Overview",
    escalationLevels: "Escalation Levels",
    productEnvironment: "Product & Environment",
    customerInformation: "Customer Information",
    watchList: "Watch List",
  },
  fields: {
    caseOverview: [
      "Case ID",
      "Sequence ID",
      "Status",
      "Severity",
      "Category",
      "Created by",
      "Created Date",
      "Last Updated",
    ],
    productEnvironment: ["Product Name", "Production Version"],
    customerInformation: ["Organization", "Project"],
  },
} as const;

/** The Attachments tab of a case (CaseDetailsAttachmentsPanel).
 *
 * Unlike cases, comments and deployments, attachments CAN be deleted — there is a
 * delete affordance per row plus a confirmation dialog — so the attachment spec
 * cleans up after itself instead of accumulating records. */
export const CASE_ATTACHMENTS = {
  /** The tab label carries a live count, e.g. "Attachments (0)". */
  tab: /^Attachments/,
  uploadButton: "Upload Attachment",
  emptyMessage: "No attachments found.",
  uploadModal: {
    title: "Upload Attachment",
    /** Opens the OS file picker via the dropzone's hidden input. */
    chooseFileButton: "Choose file",
    /** Reads "Upload" here — the "Add" variant only appears where the caller
     * passes `onSelect` to hold the file locally, which this panel does not. */
    confirmButton: "Upload",
    nameField: "Attachment name",
  },
  /** Each row reads "<name> | <size> | • | Uploaded by <email> | • | <date>". */
  row: {
    /** formatFileSize output, e.g. "788.2 KB", "30 B", "1.2 MB". */
    sizePattern: /\d+(\.\d+)? (B|KB|MB)/,
    uploadedByPrefix: /Uploaded by \S+/,
    /** formatDateTime output, e.g. "Aug 13, 2026, 9:41 PM". */
    datePattern: /[A-Z][a-z]{2} \d{1,2}, \d{4}, \d{1,2}:\d{2} [AP]M/,
  },
  /** Image rows carry a preview toggle; the label flips once expanded. */
  expandImageButton: "Expand image",
  collapseImageButton: "Collapse image",
  /** The tab label carries the count, e.g. "Attachments (1)". */
  tabCountPattern: /^Attachments \((\d+)\)/,
  deleteModal: {
    title: "Confirm Action",
    confirmButton: "Confirm",
    cancelButton: "Go Back",
  },
} as const;

/** Project dashboard (`/projects/:projectId/dashboard`), the side nav's first
 * item and the landing page for a project. */
export const DASHBOARD = {
  navItem: "Dashboard",
  pathSegment: "dashboard",
  /**
   * The four stat cards across the top (DASHBOARD_STATS), in render order.
   *
   * `clickable` records which ones open a list: Avg. Response Time is named in
   * the grid's `nonClickableKeys`, so it is a plain card while the other three
   * are buttons. Unlike the Support Center cards, none of these carry their
   * value in the accessible name, so they cannot be counted as "buttons
   * starting with a digit".
   */
  statCards: [
    { label: "Action Required", clickable: true },
    { label: "Outstanding", clickable: true },
    { label: "Closed (Last 30d)", clickable: true },
    { label: "Avg. Response Time (Last 30d)", clickable: false },
  ],
  /**
   * Where each clickable stat card leads (DashboardPage's `onStatClick`).
   *
   * The item pages are nested *under* the dashboard route, so their paths carry
   * the `dashboard/` segment — `navigate("action-required")` from the dashboard
   * resolves against the route tree, not the bare project path.
   *
   * Card label and destination title differ on every one of these: the card
   * reads "Closed (Last 30d)" while the page it opens is titled "Closed items
   * (last 30d)", so both are recorded.
   *
   * Avg. Response Time is absent on purpose — it is in the grid's
   * `nonClickableKeys` and opens nothing.
   */
  statCardTargets: [
    {
      label: "Action Required",
      pathSegment: "dashboard/action-required",
      title: "Action Required Items",
      description: "Items awaiting your response",
      emptyMessage: "No action required items.",
    },
    {
      label: "Outstanding",
      pathSegment: "dashboard/outstanding-interactions",
      title: "Outstanding Items",
      description: "View all currently active and unresolved items",
      emptyMessage: "No outstanding items.",
    },
    {
      label: "Closed (Last 30d)",
      pathSegment: "dashboard/closed-last-30d",
      title: "Closed items (last 30d)",
      description:
        "Successfully closed and resolved items during the last 30 days",
      emptyMessage: "No closed items in the last 30 days.",
    },
  ],
  /** The one card that opens nothing. */
  nonClickableStatCard: "Avg. Response Time (Last 30d)",
  /**
   * The accordion sections a stat card's item page groups its list into
   * (DashboardItemsPage's `sections`, labels inline there), in render order.
   *
   * Each section's header carries a count chip holding the search's
   * `totalRecords` — the list's real total. The rows under it are not: every
   * section fetches a single page of 10 and never loads more, so counting rows
   * would cap at 10 per section.
   *
   * A section is only rendered when its permission is on and its total is
   * non-zero, so a page lists a subset of these, and none at all when the mode
   * is empty (`statCardTargets[].emptyMessage` shows instead).
   */
  itemSections: [
    "Cases",
    "Service Requests",
    "Security Report Analysis",
    "Engagements",
    "Change Requests",
  ],
  /** ErrorIndicator's test id. It replaces a stat card's value when the stats
   * query fails, and an item section's rows when that section's search fails —
   * where the section's chip then reads 0, which is not a real total. */
  errorIndicatorTestId: "error-indicator",
  /** Sections below the stat cards. */
  sections: {
    /** Used twice on the page — the severity donut and the cases table beneath
     * it carry the same title (CASES_TABLE_HEADER_TITLE) — so specs assert it is
     * present rather than matching a single element.
     *
     * The table is also withheld on mid-size touch viewports, where the layout
     * is too cramped for it; a desktop browser gets both. */
    outstandingCases: "Outstanding Support Cases",
    /** Gated on `permissions.hasEngagements`, the same flag as the Engagements
     * nav item — which SIDE_NAV_VISIBILITY records as on for all three fixture
     * projects. */
    outstandingEngagements: "Outstanding Engagements",
    /** The five categories the engagements donut always renders, in legend
     * order (OUTSTANDING_ENGAGEMENTS_CATEGORY_CHART_DATA in
     * features/dashboard/constants/dashboard.ts).
     *
     * Rendered from that fixed list rather than from the data, so a category
     * with no outstanding engagements still appears — with a zero. Asserting
     * only the ones that happen to be non-empty would pass on a project where
     * the chart had silently dropped a category.
     *
     * "New Feature Improvement" was added to the chart after the first four;
     * a build deployed before that change renders only four, and the fifth
     * then fails as missing rather than being skipped. */
    engagementCategories: [
      "Consultancy",
      "Onboarding",
      "Migration",
      "Follow Up",
      "New Feature Improvement",
    ],
    /** Gated on `showOutstandingOpsChart` (`hasSR || hasCR`) — the same access
     * that governs the Operations nav item, so it is present for some projects
     * and withheld for others. Expected visibility per project lives in
     * DASHBOARD_OPERATIONS_VISIBILITY. */
    outstandingOperations: "Outstanding Operations",
  },
  /**
   * The Outstanding Support Cases table at the foot of the dashboard.
   *
   * Shares its title with the severity donut above it, so the subtitle is what
   * identifies this card specifically.
   *
   * Each row is a `role="row"` carrying the case's identifier as
   * "ID: <number> | <WSO2 id>" — e.g. "ID: CS0441444 | AUTOMATIONTESTCUSSUB-53"
   * — not as a bare "CS…", which is how the case detail page renders it.
   * Clicking a row opens that case.
   *
   * ⚠️ The table is populated by its own request and takes appreciably longer
   * than the 5s default assertion timeout to fill. Waiting for a row needs an
   * explicit, generous timeout; without one the failure reads "element(s) not
   * found", which looks like a wrong selector and is not.
   */
  casesTable: {
    subtitle: "Track and manage all active support tickets",
    /**
     * The table's own My Cases / All Cases switch (DASHBOARD_CASES_VIEW_TABS).
     *
     * These are tabs, not links: choosing one re-queries the table in place with
     * `createdByMe` set, leaving the dashboard URL untouched — unlike Support
     * Center's "View my cases", which navigates to a filtered list page. So the
     * request body and the rows are the only evidence the switch took.
     *
     * TabBar renders each as `role="tab"` with `aria-selected`.
     */
    viewTabs: {
      myCases: "My Cases",
      allCases: "All Cases",
    },
    /** Prefix the Created by column puts before each row's creator. */
    createdByPrefix: "Created by",
    /** Opens the filter panel. Becomes "Clear Filters (n)" once a filter is
     * applied, so this label only matches while none is. */
    filtersButton: "Filters",
    /** The same button once a filter is applied — it clears rather than toggles
     * (`formatCasesTableClearFiltersLabel`). The count makes the label change
     * with the number of active filters. */
    clearFiltersButton: (activeCount: number) =>
      `Clear Filters (${activeCount})`,
    /**
     * Filters in the panel. Each Select takes its element id from the field's
     * `filterKey` and its label from `deriveFilterLabels`, so the severity
     * control is `#severityIds` labelled "Severity".
     */
    filters: {
      severity: {
        label: "Severity",
        selectId: "severityIds",
        /** The severity option to choose, and the id it sends. Option labels are
         * display names (`mapCasesTableFilterOptionLabel`), not the API's own
         * labels — "Low (P4)" is shown as "S4(Query)" — while the request
         * carries the numeric id. */
        option: { label: "S4(Query)", id: 13 },
      },
      /** Multi-select over the project's case states minus Closed
       * (`filterCasesTableMetadataOptions`). Option labels are the API's
       * `caseStates[].label` unchanged. The table shows a Status column. */
      status: { label: "Status", selectId: "statusIds" },
      /** Multi-select over `issueTypes`; its request field is `issueIds`. The
       * table has no category column, so a case's issue type is only visible in
       * the search response. */
      category: { label: "Category", selectId: "issueTypes" },
      /** Multi-select over the project's contacts. Each option is labelled with
       * the contact's full name (email when the name is blank) and sends the
       * email in `createdBy`. The table's Created by column shows the email. */
      createdBy: { label: "Created By", selectId: "createdBy" },
      /** Multi-select over the project's deployments, sent as `deploymentIds`.
       * Only rendered when `permissions.hasDeployments` is on
       * (`includeDeploymentFilter` in DashboardPage.tsx). */
      deployment: { label: "Deployment", selectId: "deploymentIds" },
    },
    /** MUI TablePagination at the foot of the card. The table starts at 5 rows
     * (`useState(5)` in CasesTable) and offers 5, 10, 25 and 50. */
    pagination: {
      rowsPerPageLabel: "Rows per page:",
      defaultRowsPerPage: 5,
      options: [5, 10, 25, 50],
      /** MUI's default `getItemAriaLabel` strings. */
      nextPageButton: "Go to next page",
      previousPageButton: "Go to previous page",
      /** MUI's `labelDisplayedRows`: "1–5 of 36". The separator is an en dash,
       * but a hyphen is accepted too so a locale or MUI change does not break
       * the match. */
      displayedRowsPattern: /(\d+)[–-](\d+) of (\d+)/,
    },
    /** Shown in place of rows when the current view has none — notably after
     * switching to My Cases as an account that raised no cases on this
     * project, which is a legitimate state and not a failed filter. */
    emptyMessage: "No outstanding cases.",
    /** The statuses the table searches with when no status is ticked and the
     * project's filter metadata lists no open states
     * (`CASE_TABLE_OUTSTANDING_STATUS_IDS`). */
    fallbackStatusIds: [1, 10, 18, 1003, 1006],
    /** Marks a data row; the header row has no case id. */
    rowIdPattern: /ID: CS\d+/,
    /** Captures the case number out of a row's text. */
    rowCaseNumberPattern: /ID: (CS\d+)/,
  },
  /**
   * The legend of the Outstanding Operations donut. Each entry opens the
   * matching operations list, narrowed to outstanding.
   *
   * Only rendered where the Operations chart is — see
   * DASHBOARD_OPERATIONS_VISIBILITY.
   *
   * `outstandingOnly` travels in router state rather than the URL, so the path
   * alone cannot tell this apart from the unfiltered list. The "Outstanding …"
   * title is what proves the state was handed over, which is why it is asserted
   * as well as the path.
   */
  operationsLegend: [
    {
      label: "Service Requests (SR)",
      pathSegment: "operations/service-requests",
      title: "Outstanding Service Requests",
      description: "Manage and track outstanding service requests",
    },
    {
      label: "Change Requests (CR)",
      pathSegment: "operations/change-requests",
      title: "Outstanding Change Requests",
      description: "Manage and track outstanding change requests",
    },
  ],
  /**
   * The donut itself, whose slices are clickable in the same order as the
   * legend below it.
   *
   * Recharts renders each slice as an SVG `path.recharts-sector` with no
   * accessible name, so they can only be addressed structurally and by position.
   *
   * How many are drawn depends on the data, and whether a series with a count of
   * zero gets a sector is not something these specs establish — so a slice's
   * index must not be taken to mean the legend entry at the same index. Specs
   * read the severity back from the list a slice opens instead. Every fixture
   * project currently has cases at all four severities, so the question has not
   * arisen in practice.
   */
  severityChartSlice: "path.recharts-sector",
  /**
   * The severity legend of the Outstanding Support Cases donut. Each entry
   * opens the cases list filtered to that severity.
   *
   * `severityId` is the numeric id the URL carries
   * (SEVERITY_LEGEND_KEY_TO_ID); `title` and `description` are what the
   * destination renders, both derived from that id rather than from the data,
   * so they hold even for a severity with no outstanding cases.
   *
   * Entries are plain text, not buttons — the whole legend row is the click
   * target.
   *
   * S0 - Catastrophic is deliberately absent: it renders only where
   * `acceptedSeverityValues` includes P0, which is a per-project policy rather
   * than something every project shows.
   */
  severityLegend: [
    /** S0 is drawn only for Managed Cloud Subscription: the dashboard drops the
     * Catastrophic (P0) severity elsewhere (S0_SEVERITY_LABELS). `projectTypes`
     * limits which projects test this entry; entries without it apply to all. */
    {
      label: "S0 - Catastrophic",
      severityId: "14",
      title: "Outstanding S0 Cases",
      description: "Manage and track S0 outstanding support cases",
      projectTypes: ["Managed Cloud Subscription"],
    },
    {
      label: "S1 - Critical",
      severityId: "10",
      title: "Outstanding S1 Cases",
      description: "Manage and track S1 outstanding support cases",
    },
    {
      label: "S2 - High",
      severityId: "11",
      title: "Outstanding S2 Cases",
      description: "Manage and track S2 outstanding support cases",
    },
    {
      label: "S3 - Medium",
      severityId: "12",
      title: "Outstanding S3 Cases",
      description: "Manage and track S3 outstanding support cases",
    },
    {
      label: "S4 (Query) - Low",
      severityId: "13",
      title: "Outstanding S4 Cases",
      description: "Manage and track S4 outstanding support cases",
    },
  ],
  /**
   * The legend of the Outstanding Engagements donut. Each entry opens the
   * Engagements list narrowed to that type and to non-Closed states.
   *
   * These five are the whole legend — OUTSTANDING_ENGAGEMENTS_CATEGORY_CHART_DATA
   * in features/dashboard/constants/dashboard.ts. The chart matches backend
   * type labels to these names case-insensitively, so "New Feature
   * Improvement" picks up the backend type of that label (offered by the
   * deployed Engagement Type filter, see ENGAGEMENTS.engagementType). It is
   * the most recent addition: a build deployed without it renders only the
   * first four, and its test then fails on the missing entry by design.
   *
   * Unlike the severity legend, nothing about the filter reaches the URL: the
   * dashboard navigates to the bare `engagements` path and hands the type over
   * in router state (`engagementTypeId`, `engagementTypeLabel`). The `title`
   * and `description` are built from that state by EngagementsPage, so they —
   * and the request's `engagementTypeKeys` — are the only evidence the filter
   * travelled.
   */
  engagementLegend: [
    {
      label: "Consultancy",
      title: "Outstanding Consultancy Engagements",
      description: "Outstanding Consultancy engagements without closed state",
    },
    {
      label: "Onboarding",
      title: "Outstanding Onboarding Engagements",
      description: "Outstanding Onboarding engagements without closed state",
    },
    {
      label: "Migration",
      title: "Outstanding Migration Engagements",
      description: "Outstanding Migration engagements without closed state",
    },
    {
      label: "Follow Up",
      title: "Outstanding Follow Up Engagements",
      description: "Outstanding Follow Up engagements without closed state",
    },
    {
      label: "New Feature Improvement",
      title: "Outstanding New Feature Improvement Engagements",
      description:
        "Outstanding New Feature Improvement engagements without closed state",
    },
  ],
  /** What the engagements donut shows instead of a chart and legend when the
   * project has no outstanding engagements at all (CasesTrendChart's `isEmpty`
   * branch) — so there is no legend entry to click. */
  engagementsChartEmptyMessage: "No Outstanding Engagements found",
  /** ListItems' empty copy on the Engagements list when opened from the chart.
   * The chart's type filter lives outside the list's own filter state, so
   * `hasListRefinement` is false and the "yet" wording is shown rather than
   * "Try adjusting your filters". */
  engagementsListEmptyMessage: "No engagements yet.",
} as const;

/** Calls tab of a case detail page, and its Request Call modal. */
export const CASE_CALLS = {
  /** Tab label carries a live count ("Calls (0)"), so it is matched on the
   * prefix — same as the Attachments tab. */
  tab: /^Calls/,
  /** A tab every case carries whatever its status — the marker that the tab
   * strip has rendered, so an absent Calls tab means withheld rather than not
   * yet drawn. */
  alwaysPresentTab: "Activity",
  /** Statuses that allow call scheduling (CALL_SCHEDULABLE_CASE_STATUSES). A
   * case outside these — a new one, or a closed one — has no Calls tab at all. */
  schedulableStatuses: [
    "Work In Progress",
    "Awaiting Info",
    "Waiting on WSO2",
    "Solution Proposed",
    "Reopened",
  ],
  requestButton: "Request Call",
  modal: {
    title: "Request Call",
    description: "Schedule a call with our support team.",
    /** `<input type="datetime-local">`, so it takes a "YYYY-MM-DDTHH:mm" value.
     * Addressed by id: the label carries a required marker and MUI does not tie
     * it to the input with `for`. */
    preferredTimeInputId: "preferred-time-0",
    durationLabel: "Meeting Duration *",
    reasonLabel: "Reason *",
    /** Same wording as the button that opened the modal, so any locator for it
     * must be scoped to the dialog. */
    submitButton: "Request Call",
    cancelButton: "Cancel",
    /** Adds another preferred time. Disabled at the maximum. */
    addTimeButton: "Add preferred time",
    /** Removes one, by 1-based position. The first row's is always disabled —
     * a request must keep at least one preferred time. */
    removeTimeButton: (position: number) => `Remove preferred time ${position}`,
    /** MAX_PREFERRED_TIMES in RequestCallModal. */
    maxPreferredTimes: 3,
    /** Every duration on offer, in the order the select lists them. */
    durationOptions: ["15 minutes", "30 minutes", "45 minutes", "1 hour"],
  },
  /** A call request as CallRequestCard renders it. */
  card: {
    title: "Call Request",
    preferredTimesLabel: "Preferred Times",
    durationLabel: "Duration",
    /** The card always renders raw minutes, whatever the modal called the
     * option ("1 hour" is shown as "60 minutes"). */
    durationPattern: /\d+ minutes/,
    reasonLabel: "Reason / Notes",
    /** Rendered in place of a value the request does not carry. */
    emptyValue: "--",
    /** State a newly created request opens in. */
    pendingState: "Pending on WSO2",
    /** Opens the same modal in edit mode. Disabled once the request reaches a
     * terminal state, so a request an engineer has closed cannot be edited. */
    rescheduleButton: "Reschedule",
    /** Opens the cancellation dialog. Disabled on a terminal request, which is
     * what makes cancelling a one-way move. */
    cancelButton: "Cancel",
  },
  /** Confirmation dialog behind a card's Cancel button. Its own Reason is
   * required and is separate from the reason the call was requested for. */
  cancelModal: {
    title: "Confirm Action",
    reasonInputId: "cancel-call-reason",
    confirmButton: "Confirm",
    goBackButton: "Go Back",
  },
  /** The same modal in edit mode, reached from a card's Reschedule button.
   *
   * It offers only the preferred times and the duration — the Reason field is
   * not rendered when editing (`{!isEdit && …}` in RequestCallModal), so a
   * reschedule cannot change why the call was asked for. */
  editModal: {
    title: "Edit Call Request",
    description:
      "Update preferred times and meeting duration for this call request.",
    submitButton: "Update Call Request",
  },
  /** Shown *instead of* the request modal when the profile has no time zone
   * (CallsPanel.handleOpenModal returns early). A prerequisite of the account,
   * not something a spec can set up, so specs name it in their failure message
   * rather than trying to work around it. */
  timeZoneDialogTitle: "Time Zone Not Set",
} as const;

/** Support Center landing page (`/projects/:projectId/support`), reached from
 * the side nav. Its Outstanding Cases card is the only entry point to the
 * filtered "my cases" list — the URL is otherwise undiscoverable in the UI. */
export const SUPPORT_CENTER = {
  navItem: "Support",
  pathSegment: "support",
  outstandingCases: {
    title: "Outstanding Cases",
    /** Footer buttons of the card, in render order. */
    myCasesButton: "View my cases",
    allCasesButton: "View all cases",
  },
  /** The Chat History card, beside Outstanding Cases. Its footer buttons open
   * the conversations list, filtered or not. */
  chatHistory: {
    title: "Chat History",
    myChatHistoryButton: "View my chat history",
    allChatHistoryButton: "View all chat history",
  },
  /** Every list reached from Support Center offers this, because the card sets
   * `returnTo` on navigation. The cases list falls back to a plain "Back" when
   * it is opened any other way, so this label doubles as a check that the
   * card wired `returnTo` up. */
  backButton: "Back to Support Center",
  /**
   * The four stat cards across the top (SUPPORT_STAT_CONFIGS), in render order,
   * each with the list it opens (SupportPage's `handleStatClick`).
   *
   * `label` is the card; `title` is the heading of the page it opens. They are
   * not always the same string — the "Resolved via Chat" card is parenthesised
   * and its destination heading is not.
   *
   * A card navigates whatever its count, including zero, so specs assert the
   * destination page rather than its rows.
   */
  statCards: [
    {
      label: "Outstanding Cases",
      pathSegment: "support/cases",
      query: "statusFilter=active",
      title: "Outstanding Cases",
      description: "Cases that are currently in progress",
    },
    {
      label: "Active Chats",
      pathSegment: "support/conversations",
      query: "statusFilter=active",
      title: "Active Chats",
      description: "Conversations currently in progress",
    },
    {
      label: "Resolved Cases (Last 30d)",
      pathSegment: "support/cases",
      query: "statusFilter=resolved",
      title: "Resolved Cases (Last 30d)",
      description: "Cases that have been resolved during the last 30 days",
    },
    {
      label: "Resolved via Chat (Last 30d)",
      pathSegment: "support/conversations",
      query: "statusFilter=resolvedViaChat",
      title: "Resolved via Chat Last 30d",
      description:
        "Conversations that were resolved via chat during the last 30 days",
    },
  ],
  /**
   * What `?statusFilter=resolved` narrows the cases list to (AllCasesPage).
   *
   * The page looks up the case state labelled `CaseStatus.CLOSED` in
   * `GET /projects/{id}/filters` and sends its id as `filters.statusIds`, and
   * adds `getLast30DaysUtcRange()` — `closedStartDate` = now − 30 days and
   * `closedEndDate` = now, both UTC, second precision (`YYYY-MM-DDTHH:MM:SSZ`).
   */
  resolvedCases: {
    closedStatusLabel: "Closed",
    windowDays: 30,
  },
} as const;

/** Cases list (`/projects/:projectId/support/cases`).
 *
 * One page serves several lists: `?createdByMe=true` makes it My Cases, and its
 * heading, description and Created By filter all change with it (AllCasesPage). */
export const CASES_LIST = {
  pathSegment: "support/cases",
  /** Default placeholder of ListSearchPanel's input. */
  searchPlaceholder: /Search cases/,
  /** Query string "View my cases" navigates to. */
  myCasesQuery: "createdByMe=true",
  /** ListPageHeader copy, selected by the query string. */
  myCases: {
    title: "My Cases",
    description: "Manage and track your support cases",
  },
  allCases: {
    title: "All Cases",
    description: "Manage and track all your support cases",
  },
  /** ListResultsBar renders "Showing X of Y cases". */
  resultsCountPattern: /Showing (\d+) of (\d+) cases/,
  /** Prefix ListCard puts before the creator on every row that has one. */
  createdByPrefix: "Created by ",
  /** ListCard's "Updated <date>" footer, which — unlike "Created by" — every
   * row renders (it falls back to "Updated Not Available"). The lookahead keeps
   * the results bar's "Updated on" sort option from ever counting as a row. */
  rowUpdatedPattern: /Updated (?!on\b)/,
  /** ListItems' empty state: "No cases found. Try adjusting…" when the list
   * carries a filter (statusFilter=resolved puts the Closed id into the
   * filters, so that is the one it shows), "No cases yet." otherwise. */
  emptyStatePattern: /^No cases (found|yet)\b/,
  /** Opens the filter panel (ListSearchBar). The panel is collapsed by default,
   * so no filter label is in the DOM until this is clicked. Its label becomes
   * "Clear Filters (n)" once any filter is applied — these specs apply none. */
  filtersButton: "Filters",
  /** The same toggle in either of its states — "Filters", or "Clear Filters (n)"
   * once a search term or filter is active. Used where the assertion is about
   * the search panel being present or absent at all, so a persisted filter
   * relabelling the button cannot make "absent" pass on a technicality. */
  filtersButtonAnyState: /^(Clear )?Filters\b/,
  /** Label of the Created By filter (deriveFilterLabels("createdBy")), which is
   * withheld on My Cases since the list is already narrowed to one creator. */
  createdByFilterLabel: "Created By",
  /** A filter offered on every cases list, whatever the query string. Used to
   * prove the panel is open, so "Created By is absent" cannot pass merely
   * because nothing is rendered. */
  /** The Export control on the cases list (CaseListCsvExportButton).
   *
   * A button that opens a menu, not a direct download — so clicking "Export"
   * alone does nothing but reveal the two formats. Its label flips to
   * "Exporting..." while a file is being built, which is also when it is
   * disabled.
   *
   * Both formats resolve to an anchor with a `download` attribute
   * (`utils/csv.ts` and `utils/pdf.ts`), so Playwright observes them as real
   * download events rather than navigations. */
  export: {
    button: "Export",
    /** Shown while an export is in flight; the control is disabled meanwhile. */
    busyButton: "Exporting...",
    csvItem: "Export to CSV",
    pdfItem: "Export to PDF",
    /** `cases[-<project>]-YYYY-MM-DD.<ext>` — see downloadCaseListCsv. */
    filenamePattern: (extension: string): RegExp =>
      new RegExp(`^cases.*-\\d{4}-\\d{2}-\\d{2}\\.${extension}$`),
    /** Shown instead of a download when the result set is empty. */
    emptyMessagePattern: /no .*(cases|results)/i,
  },
  severityFilterLabel: "Severity",
} as const;

/** Case detail page (`/projects/:projectId/support/cases/:caseId`).
 *
 * The state-change buttons come from `getAvailableCaseActions(status)`: an open
 * case offers the "Closed" action, rendered in present tense as "Close" by
 * `toPresentTenseActionLabel`. Clicking it opens a confirmation dialog rather
 * than closing outright. */
/** The Knowledge Base tab of a case (CaseKnowledgeBaseRecommendations).
 *
 * Articles are recommended by the backend from the case's title, description
 * and activity — so a case raised from a Novera conversation, which carries the
 * question as its description, is the reliable way to get recommendations.
 *
 * Like Attachments and Calls, the tab label carries a live count, so it is
 * matched by prefix and never exactly. */
export const CASE_KNOWLEDGE_BASE = {
  /** "Knowledge Base (3)" — matched by prefix. */
  tab: /^Knowledge Base/,
  /** The same label with the count captured. */
  tabCountPattern: /^Knowledge Base \((\d+)\)/,
  /** Shown when the backend returned no recommendations. */
  emptyMessage: "No matching knowledge base articles were found for this case.",
  /** The endpoint the tab calls. Asserting on it separates "the UI failed to
   * render articles" from "the service returned none" — two very different
   * defects that look identical on screen. */
  recommendationsPath: "/conversations/recommendations/search",
  /** Shown when the case carries too little text to recommend from. */
  needsContentMessage:
    "Add a title or description, or post activity on this case, to request",
} as const;

/** The Escalate Case action and its modal (CaseDetailsActionRow +
 * EscalateCaseModal).
 *
 * Escalation walks a case up five levels, EL1..EL5. A freshly created case sits
 * at level 0, so the first escalation is EL0 → EL1 and notifies the Team Lead.
 *
 * The action is not universally available, and the conditions are worth knowing
 * before writing an assertion against it (`showEscalateButton`):
 *   - the case carries an escalation level at all (null hides the button),
 *   - its status is not "Closed",
 *   - it is not already at EL5 (ESCALATION_MAX_LEVEL_ID), and
 *   - levels 3 and 4 additionally require the current user to be a project Lead
 *     (ESCALATION_LEAD_REQUIRED_FROM_LEVEL) — so a non-Lead can escalate a new
 *     case to EL1 but cannot take one past EL3.
 */
export const CASE_ESCALATION = {
  /** Opens the modal. Present only under the conditions above. */
  button: "Escalate Case",
  /** Appears once a case is escalated, and is how the detail page shows the
   * escalation took effect. */
  deescalateButton: "De-escalate Case",
  modal: {
    /** Title interpolates the notified role, e.g. "Escalate to Team Lead
     * Escalation" for the EL0 → EL1 step. Matched as a pattern because the role
     * changes with the level. */
    titlePattern: /Escalate to .+ Escalation/,
    currentLevelLabel: "Current Level:",
    nextLevelLabel: "Next Level:",
    notifiedLabel: "Who will be notified:",
    /** The reason textarea. It carries an explicit aria-label, unlike most
     * fields in this app. */
    reasonField: "Reason for escalation",
    /** Reads "Escalating..." while the POST is in flight. */
    confirmButton: "Confirm Escalation",
    cancelButton: "Cancel",
  },
  /** Role notified at each step, keyed by the level being escalated FROM.
   * Mirrors ESCALATION_NEXT_LEVEL in supportConstants.ts. */
  notifiedRole: {
    "0": "Team Lead",
    "1": "Technology Unit Head",
    "2": "CRE Head",
    "3": "CCO / CRO",
    "4": "CEO",
  } as Record<string, string>,
  /** Toast shown by the action row on success. */
  successMessage: "Case escalated successfully.",
  /** Header chip shown once a case is escalated, e.g. "Escalated to EL1".
   *
   * The level here is the API's own `escalationLevel.label`, not a string the
   * UI builds from the id — so asserting it is a check that the backend
   * recorded the new level, not just that the modal closed. */
  escalatedChip: (level: string): string => `Escalated to ${level}`,
  /** The case detail tab holding the history. Like Attachments and Calls, the
   * label carries a live count — "Escalation (0)" before the first escalation,
   * "Escalation (1)" after — so it is matched by prefix, never exactly. */
  tab: /^Escalation/,
  /** The same label with its count captured, for asserting the tally moved. */
  tabCountPattern: /^Escalation \((\d+)\)/,
  history: {
    /** Panel heading inside the Escalation tab. */
    heading: "Escalation History",
    /** Shown when a case has never been escalated. */
    emptyMessage: "No escalations recorded for this case.",
    /** Each record renders a previous-level and a current-level chip; the panel
     * also pins the case's initial EL0 state at the bottom of the list. So
     * after a first escalation "EL0" appears more than once and "EL1" exactly
     * once — assert counts accordingly. */
    levelLabel: (level: number): string => `EL${level}`,
  },
  /** Level ids 3 and 4 need a project Lead to go further. */
  leadRequiredFromLevels: ["3", "4"],
  /** The De-escalate modal.
   *
   * Unlike escalation, the reason here is OPTIONAL — Confirm De-escalation is
   * gated only on the request being in flight — so a test must not assert the
   * button is disabled while the field is empty. */
  deescalateModal: {
    title: "De-escalate Case",
    subtitle: "This will remove the escalation from this case.",
    reasonField: "Reason for de-escalation",
    /** Reads "De-escalating..." while the POST is in flight. */
    confirmButton: "Confirm De-escalation",
    cancelButton: "Cancel",
  },
  /** Toast shown on a successful de-escalation. */
  deescalateSuccessMessage: "Case de-escalated successfully.",
  /** Who may de-escalate: a CS admin, a project Lead, or — at levels 1-3 only —
   * whoever raised the escalation (ESCALATION_DEESCALATE_CREATOR_ELIGIBLE_LEVELS).
   * The test account qualifies on the last of those, having just escalated. */
  deescalateCreatorEligibleLevels: ["1", "2", "3"],
} as const;

export const CASE_DETAIL = {
  /** URL segment every case detail page carries. */
  pathSegment: "support/cases",
  /** URL segment for a security report analysis, which reuses the same header. */
  sraPathSegment: "security-center/security-report-analysis",
  /** URL segment for a service request, which reuses the same header too. */
  serviceRequestPathSegment: "operations/service-requests",
  /** URL segment for an announcement — also the same header. */
  announcementPathSegment: "announcements",
  /** The app's <main> region (AppShellLayout). Actions must be scoped to it:
   * the promo banner outside it renders its own dismiss control also named
   * "Close", which otherwise makes the locator ambiguous. */
  mainTestId: "app-main",
  closeButton: "Close",
  /** The comment editor's test id. The shared Editor hardcodes this id, so the
   * Activity tab's comment box carries the same one as the case form's
   * description field. */
  commentEditorTestId: "case-description-editor",
  /** Status shown in the header chip once the case is closed. */
  closedStatus: "Closed",
  /** The header row renders, in order: WSO2 case id, case number, a status chip,
   * a severity chip, then the subject. None carry ids or test ids, so they are
   * addressed positionally within the header — see CaseDetailPage. */
  header: {
    /** Case states the header may show, for asserting the value is a real one
     * rather than a placeholder. Mirrors CaseStatus in supportConstants.ts. */
    states: [
      "Open",
      "Work In Progress",
      "Awaiting Info",
      "Waiting On WSO2",
      "Solution Proposed",
      "Reopened",
      "Closed",
    ],
  },
  /** Label on the Details tab. The header shows the same value, so the view spec
   * asserts it there rather than switching tabs. */
  wso2CaseIdLabel: "Sequence ID",
  confirmDialog: {
    title: "Confirm State Change",
    confirmButton: "Confirm",
    cancelButton: "Cancel",
  },
} as const;

/** Settings → Registry Tokens (SettingsRegistryTokens, GenerateTokenModal,
 * DeleteTokenModal). Token names must match REGISTRY_TOKEN_ROBOT_NAME_REGEX:
 * lowercase letters, digits and dashes. */
export const REGISTRY_TOKENS = {
  tab: "Registry Tokens",
  generateUserButton: "Generate User Token",
  generateDialogTitle: "Generate User Token",
  nameLabel: "Token Name",
  generateButton: "Generate Token",
  cancelButton: "Cancel",
  createdDialogTitle: "Token Created Successfully",
  secretLabel: "Token Secret",
  closeButton: "Close",
  duplicateError: "A token with this name already exists.",
  rowActions: "Token actions",
  deleteMenuItem: "Delete Token",
  deleteDialogTitle: "Delete Registry Token",
  deleteButton: "Delete",
} as const;

/** Registry token row actions beyond delete (RegenerateTokenModal). */
export const REGISTRY_TOKEN_ACTIONS = {
  regenerateMenuItem: "Regenerate Secret",
  regenerateDialogTitle: "Regenerate Token Secret",
  regenerateButton: "Regenerate Secret",
  regeneratedDialogTitle: "Token Regenerated Successfully",
  newSecretLabel: "New Token Secret",
} as const;

/** Registry Tokens → Service Tokens sub-tab (admins only) and its dialog. */
export const REGISTRY_SERVICE_TOKENS = {
  /** Sub-tab label carries a count: "Service Tokens (3)". */
  tab: /^Service Tokens/,
  generateButton: "Generate Service Token",
  generateDialogTitle: "Generate Service Token",
  createdForLabel: "System User (Created For)",
} as const;

/** Membership Roles checkboxes in Settings → User Management → Add User
 * (ADD_USER_ROLES). Each label is followed by a description, so tests match
 * the leading name. System User is exclusive of the others. */
export const SETTINGS_ROLE_LABELS = {
  admin: "Admin",
  portalUser: "Portal User",
  securityContact: "Security Contact",
  systemUser: "System User",
  others: ["Admin", "Lead", "Portal User", "Security Contact"],
} as const;

/** Role badges a user row shows (getRoleBadges). Note Security Contact is
 * badged "Security User". */
export const SETTINGS_ROLE_BADGES = {
  admin: "Admin",
  portalUser: "Portal User",
  securityUser: "Security User",
  systemUser: "System User",
} as const;

/** Operations hub → change requests → a change request's PDF
 * (OPERATIONS_HUB_FOOTER_VIEW_ALL_CR, ChangeRequestDetailsPage). The PDF is
 * built in the browser and handed over as a download. */
export const CHANGE_REQUEST_PDF = {
  operationsNavItem: "Operations",
  viewAllButton: "View all change requests",
  downloadButton: "Download Change Request PDF",
} as const;

/** The portal home (`/`), reached from the header's "Customer Portal" link: a
 * Projects table and a Cases table (UserGlobalSearch). Headings carry totals,
 * e.g. "Projects (3)", "Cases (571)". */
export const PORTAL_HOME = {
  headerLink: "Customer Portal",
  projectsHeading: /^Projects \((\d+)\)$/,
  casesHeading: /^Cases \((\d+)\)$/,
  projectColumns: ["Project Key", "Name", "Status", "Action Required", "Outstanding", "Active Chats"],
  caseColumns: ["Details", "Case Type", "Severity", "Status", "Created by", "Created on", "Project"],
  /** Shown under the cases table when it holds more than it renders. */
  viewMoreButton: /^View More \((\d+) more\)$/,
} as const;

/** The license footer at the end of an expanded deployment card
 * (DeploymentCardLicenseFooter). The file is built client-side from the
 * `POST .../deployments/{id}/license` response and saved as
 * `subscription-<deployment name>.json` (useDownloadDeploymentLicense). */
export const DEPLOYMENT_LICENSE = {
  downloadButton: "Download License",
  filenamePattern: /^subscription-.+\.json$/,
  requestPathPattern: /\/projects\/[^/]+\/deployments\/[^/]+\/license$/,
} as const;
