# Approvals — requirements

**Status:** describes what the service does today, not what anyone planned.
Items marked **Confirm** are things the code does that a product owner should check are
intended; they are collected in section 7.

**Audience:** product owners, CS leads, QA, and engineers new to the service.

---

## 1. Purpose

A portal banner or a customer announcement reaches many people at once, so a second person
must look at it before it goes out. An **approval request** records that ask and the answer:
what is being approved, who asked, who approved or rejected it and when. The approvers are
emailed when one is asked for, and the requester when it is decided.

The table is generic (a kind and the id of the thing), so another kind of content can be added
without a new table. Today the kinds are **banner** and **announcement**.

## 2. Who is involved

| Who | What they do |
|---|---|
| Requester | An admin (banner) or an announcement creator (announcement) who asks for approval. |
| Approver | A person with the approver role, or an admin, who approves or rejects in the CSM portal. |
| The CSM portal backend | The only caller allowed to use these routes. It decides who is an approver, and finds the approvers' email addresses. |
| Notification service | Sends the emails from the events this service publishes. |

## 3. A request

A request is in one state: **pending**, **approved**, **rejected** or **cancelled**. A thing
has at most one pending request at a time.

**APR-100** The service shall open a pending request for a banner that is a draft or
unpublished, recording the person who asked and a fingerprint of the banner (its HTML, both
portal switches, start and end). A second pending request for the same banner is refused (409,
code `approval_already_pending`); a published banner is refused (409, `approval_not_applicable`).
The title is the caller's, or "Banner:" and the first words of the banner's text.

**APR-101** An announcement's request shall be opened by submitting the announcement, never
through the create route (which refuses it), and shall carry the subject as its title and the
description as its summary.

**APR-102** The service shall let an approver **approve** or **reject** a pending request (the portal and the emails call rejecting "requesting changes": a rejected announcement is back in Drafted so its creator can edit it and send it for approval again). Rejecting needs
a note. A request that is not pending is refused (409, `approval_not_pending`), and when two
approvers answer at the same moment exactly one wins.

**APR-103** The person who asked shall never approve or reject their own request (403, code
`approval_self_decision`). The rule is checked on the stored request under its lock, not only
by hiding a button. Only the person who asked can **cancel** it (403, `approval_requester_only`).

**APR-104** Approving a banner request shall be refused (409, `approval_content_changed`) when
the banner has changed since the request was made, or is gone: the approver must approve what
was asked for. Saving a banner with different content cancels its pending request.

**APR-105** An approved banner request lets the banner be published only while the banner is
still what was approved. The request shows `stale: true` once it is not. See
[portal banners](portal-banners.md), CUS-125.

**APR-106** Approving an announcement request shall move the announcement to approved, in the
same transaction, never by its author or submitter. Rejecting or cancelling it sends the
announcement back to draft, so the dry run and the audience are done again. See
[announcements](announcements.md), COL-205.

**APR-107** Asking for approval shall publish `approval.requested` unless the requester chose not to email
(`sendEmail` false: nothing is published or saved). The approvers are `notifyEmails` (To) and the people the requester adds are `ccEmails` (Cc), both passed by
the portal backend: well-formed plain addresses, once each across both lists, the requester left out, at most 70 in all. The two lists and the requester's note
(`message`, HTML, at most 20000 characters) shall be saved on the request (`recipients`, `ccRecipients`, `message`) and returned with it. The event carries each
approver's first name for the greeting. Approving or rejecting shall publish `approval.decided` to the requester and the saved To list, copying the saved Cc list, so the
decision reaches the same people. A publish that fails, or no publisher at all, never fails the call. The portal starts a request for the same banner or announcement
from the last saved Cc list.

**APR-108** Requests shall be listed newest first, with the filters entity type, entity,
status and requester, in pages of 20 (at most 50). One request is read with a preview of what is
being approved (the banner's HTML and switches, or the announcement's subject and
description, and for an announcement who it is sent to, `audience`, worded by `DescribeAnnouncementAudience`); a banner's preview is left out once its request is cancelled or rejected, since the banner may then hold a draft nobody submitted. Responses are not cached.

**APR-109** Every route shall be accepted only from the CSM portal backend acting for a
signed-in person. Whether that person is an approver or an admin is the backend's check, the
same split as banners and the de-escalators.

## 4. Rules that keep it honest

- The banner's row and the request row are locked together, entity first, in the order the
  banner and announcement writers take them, so a decision and a save wait for each other.
- Reading a request never returns the fingerprint.

## 5. Events

| Event | When | Recipients |
|---|---|---|
| `approval.requested` | A request is opened | The approvers named by the caller |
| `approval.decided` | A request is approved or rejected | The requester |

Both go to the shared case-events topic, keyed by the request id.

## 6. Not covered

An announcement's subject and description can still be edited after approval, and publishing
does not re-check them against what was approved (see announcements, COL-206).

## 7. Open questions

1. **Approvers with no role configured.** When the portal backend finds no approvers to email,
   the request is still opened and the event published with no recipients. Should it refuse
   instead? (**Confirm**)
2. **Announcements approved before this existed** have no request; approving one creates it
   and approves it in one step, so they keep working.

## 8. Where this is implemented

| Area | Where (entity-service) |
|---|---|
| Table | migration `0337_approval_request.sql` |
| Rules and decisions | `internal/repository/approval_request_repo.go` (`decideApprovalTx`) |
| Service, events | `internal/service/approval_request_service.go`, `internal/events/approval.go` |
| Routes | `POST /approval-requests`, `GET /approval-requests/{id}`, `POST …/search`, `POST …/{id}/approve`, `…/reject`, `…/cancel` |
| Banner gate | `internal/repository/portal_banner_repo.go` (`Update`), `internal/service/portal_banner_service.go` |
| Tests | `approval_request_service_test.go`, `approval_request_repo_integration_test.go`, `domain/approval_request_test.go` |
