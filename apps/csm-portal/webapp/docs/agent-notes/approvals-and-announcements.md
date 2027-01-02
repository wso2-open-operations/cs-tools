# Approvals, Announcements sections and Title Case labels

Read before changing `features/csm-approvals`, the Banners approval controls, the Announcements page sections, or a tab or tile label.

## Approval requests for banners and announcements (`features/csm-approvals`, `/approvals`)

A banner or an announcement is published only after a second person approves it; the decision used to be taken offline by email.
The backend owns the rules (entity-service's `approval_request` table, `apps/csm-portal/backend`'s `PermApproveRequest`); the
webapp shows the state and offers only what would not be refused.

- **Who may decide.** `usePortalAccess().canApproveRequests` is `admin` or the `approver` role (`PORTAL_ROLE.approver`, the key
  `GET /users/me` returns). `approver` also grants portal entry on its own (it is in `ROLES_THAT_GRANT_ACCESS`), because the backend lets an approver who holds
  nothing else read the approval requests (`PermViewApprovals`); every other flag stays off for them. The requester never decides their own request: `ApprovalDecisionPanel` compares the token's
  email to `requestedBy` ignoring case (`sameEmail`) and shows Cancel request instead of Approve/Reject; entity-service refuses it
  too (403 `approval_self_decision`). Reject needs a note. **Sending for approval (`ApprovalEmailOptions`)**: the banner dialog, the announcement draft dialog and both create forms show "Email the approvers" (checked by default), which reveals "Also notify" (Cc, `ApprovalRecipientsField`) and a rich text "Message to the approvers" (the shared `Editor`); unchecked, it hides them and says a link is shown instead. The editor shows an `N / 20,000 characters` counter (the HTML length, in characters as the backend counts them: `approvalMessageLength`), and the Submit and Request approval buttons are disabled while it is over the limit (`approvalMessageTooLong`). `approvalEmailBody` builds the request fields (`sendEmail: false` alone when off; `extraRecipients` and `message` only when set) for `useRequestBannerApproval` and `useSubmitAnnouncementRequest`. With the email off, the banner dialog and the create forms open `ApprovalLinkDialog` after the request is made, and a pending announcement in `AnnouncementRequestDialog` keeps showing `ApprovalShareLink` (copy icon and the `/approvals/<id>` link) while nobody was emailed (`onlyWhenNotEmailed`); the approver opens the link to approve or request changes. The approval page shows the requester's message (sanitised with `sanitizeAnnouncementHtml`). **Sending again starts from the saved people**: `useSavedApprovalRecipients` reads the entity's latest request (`GET /approval-requests?entityType=&entityId=&limit=1`) and fills "Also notify" with its `ccRecipients` until the requester edits the list; the decision email goes to the requester and the approvers, copying that list, with the same subject.
- **Pages.** `/approvals` (tabs Pending | All, a type filter; `GET /approval-requests?status=&entityType=&limit=&offset=`) and
  `/approvals/:id` (`GET /approval-requests/{id}`, which also returns a `banner` or `announcement` preview at the top level: the banner HTML, sanitised and drawn
  like the Banners preview, or the announcement subject and description). The nav entry has no `requires` (the list is a plain
  read), and the e-mail links open `/approvals/:id` for any signed-in staff user.
- **Banners** (`CsmBannersPage`). Each card carries an approval chip from `GET /portal-banners/manage`'s per-banner `approval`
  (`bannerApprovalChip`), a View approval link, and **Request approval** (`POST /approval-requests` `{entityType:"banner",
  entityId}`; the BFF works out who to e-mail) while none is pending or a still-valid approval exists (`canRequestBannerApproval`).
  In the edit form the **Published** status is disabled until the latest request is approved and not `stale`
  (`isBannerPublishable`): `stale` is the backend's verdict that the content changed after approval. A new banner is saved as a
  draft first. The backend still answers 409 `approval_required` for a publish without a matching approval, and its message
  shows in the dialog.
- **Announcements.** `AnnouncementRequestDialog`'s Approve (was "Mark as approved", gated by `canWrite`) needs
  `canApproveRequests` and a different person from the creator; the dialog says "Waiting for an approver" / "Someone else has to
  approve a request you created" instead of a dead button. Submit and the rest of the flow are unchanged.
- **Cache.** Every decision, cancel and banner request invalidates the approvals list and detail, the banners list and the
  announcement request queries (`refreshApprovals`).

## Labels for tabs, sections and tiles are Title Case

A tab, section or tile whose label is two or more words capitalises each word: **User Management**, **Escalation Access**, **Audit Log**, **Internal Accounts**, **Product Catalogue**, **Release Lines**, **Pending Approval**. This covers Settings (`csmNavItems.ts`, `productsNavItems.ts`, the page headings and aria labels that repeat them) and the tabs and filter choices of a list page. Sentence case stays for buttons, field labels, helper text and chips ("Approval not requested"). A new nav node, tab or tile follows the rule, and a test that finds one by its name uses the capitalised name.

**Announcements** has two sections (tabs), and both filters are called **State**. **Announcements** lists what has been sent to customer projects: State is All, Open or Closed (Open is every live case state), beside the search and project filters. **Requests** is where announcements are created: State is All, Drafted, Pending Approval, Approved or Published (it opens on Pending Approval), and the table is the request list. Requests is shown only to someone who can create announcements (the `announcement_creator` role with write access, or an admin); everyone else sees no tabs and the page does not ask for the request list. Do not merge the two into one filter: Open and Closed describe a sent announcement, the others describe one still being made. **Banners** list tabs are Published, Draft, Pending Approval and Unpublished; a banner with a pending approval request is listed under Pending Approval, and one whose changes were requested stays under its status tab (Draft or Unpublished) with a "Changes requested" chip (the request status `rejected` is shown that way everywhere; there is no "reject" in the UI or the emails).

- Publishing an announcement takes the server claim (`usePublishClaim`) before creating cases and releases it after; a 409 means someone else is sending. Once the claim is held the send re-reads the request and the deliveries (merged with what the dialog already knew) and works from those, not from what the dialog loaded.
- The banner list offers "Request approval" only when a portal is selected; the request notice follows `recipients` in the response, not the checkbox.
- A follow-up on a published announcement is written in the dialog, sent for approval with the same email options (`ApprovalEmailOptions`), and listed with its state (`useListAnnouncementRequestUpdates`). Only an approved one shows "Post to cases": it takes the update's claim (`useAnnouncementUpdatePost`), posts the text the claim returns to every case not already in its `postedCaseIds` (recording each as it goes out), records it as posted, then releases. `usePostAnnouncementUpdateComments` keeps no progress between calls; the server record is the only source of what to skip. Sending one for approval also posts it, best effort, as a comment on the announcement's dry-run sample case (test project only) so the approver can open it. The approvals page labels these "Announcement update" and shows the follow-up text above the announcement it follows.
