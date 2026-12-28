# WSO2 Cloud tab: runbook

What to do when something in the CSM portal's WSO2 Cloud tab goes wrong. Each entry says what you see, what it
means and what to do. How it works and why is in the component docs (`apps/csm-portal/backend/CLAUDE.md`,
"WSO2 Cloud requests"; `apps/csm-portal/webapp/CLAUDE.md`, "WSO2 Cloud tab"; `entity-service/CLAUDE.md`,
"WSO2 Cloud requests").

**Two things are always safe:**

- **Approving again after a failed approval.** The request stays pending. Usually the failure came before WSO2
  Cloud changed anything. If the upgrade was applied but the portal could not record it (the "In 5 minutes,
  approve the request again" row below), wait the 5 minutes first. Either way, approving again does nothing twice:
  a billing account it already made is reused, and a subscription already on the plan only gets its contract end.
- **Retrying a failed Salesforce link.** The upgrade stays applied whatever the link does.

**Who to ask:**

- **WSO2 Cloud team:** billing, the Directory API, credentials and allowed IPs.
- **Salesforce team:** Organization records, accounts and projects.
- **DevOps:** the deployment's settings.

## Upgrades and approvals

| You see | It means | Do |
|---|---|---|
| "WSO2 Cloud is not connected" (503), no regions in the region list | The CSM backend has no WSO2 Cloud connection: `WSO2_CLOUD_APPLY_MODE` is empty, or `WSO2_CLOUD_REGIONS` is not set | DevOps: set `WSO2_CLOUD_APPLY_MODE=billing_api`, the regions and each region's settings (see `.env.example`). With a setting missing, the backend refuses to start, so its log names the missing one |
| Approval refused with WSO2 Cloud's own reason (409, `wso2_cloud_refused`) | WSO2 Cloud said no: usage over the new plan's limits, a linked product ("the plan of this product follows the org's other products"), or a change that has to wait for the period end | Read the reason, fix it in WSO2 Cloud or with the customer, then approve again. For a linked product, reject the request and raise the upgrade for the product it follows. If it cannot be fixed, reject the request |
| "The subscription this request names is no longer in WSO2 Cloud" (409) | The subscription changed or went away after the request was raised. Nothing was changed | Cancel the request and raise it again against the current subscription |
| "The subscription this request names is for another product" (409) | The request was raised with a product that is not its subscription's. Nothing was changed | Cancel the request and raise it again from the organization's page |
| The contract end "is no longer after today" (409) | The request waited until its contract end date passed | Reject the request and raise it again with a later contract end |
| "The customer's Salesforce account no longer has an active subscription" (409) | Between raising and approving, the customer's subscription lapsed in Salesforce. Nothing was applied | Check the account in Salesforce. If it has lapsed, reject the request and raise an internal upgrade if one is still wanted |
| `wso2_cloud_billing_account_unclear` (409) | The org has several active wire billing accounts and none is clearly the right one. Nothing was created | WSO2 Cloud team: close the wrong account. Then approve again |
| Approval failed with 502 | WSO2 Cloud did not let the CSM backend in (a missing scope, or the environment's outbound IPs are not allowed through WSO2 Cloud's VPN-only firewall), or another unexpected error | WSO2 Cloud team: check the `CSM_PORTAL` client's scopes and the allowed IPs. The backend log has the detail |
| "WSO2 Cloud billing could not answer just now" (503) | WSO2 Cloud's billing could not record the change, so it did nothing | Approve again later |
| "In 5 minutes, approve the request again; repeating it is safe" (503) | The upgrade was applied in WSO2 Cloud but the portal could not record it. The backend logs `alert=wso2_cloud_approval_not_recorded` | Wait 5 minutes and approve again. This is safe: the change is not applied twice |
| "WSO2 Cloud may have made the change, but its answer was lost. In 5 minutes, approve the request again" (503) | WSO2 Cloud's billing did not answer clearly after the change was sent (the connection broke, the answer was cut short, or it answered 5xx). The change may have been made. The backend keeps the claim and logs `alert=wso2_cloud_approval_not_recorded` | Wait 5 minutes and approve again. This is safe: the billing account is reused and a plan already set is not changed again. If it keeps happening, ask the WSO2 Cloud team whether billing is healthy |
| Approval refused because another approval is being applied (409) | Another approver (or a double click) is applying the same request | Wait. A stuck attempt lets go after 5 minutes |
| "An approval is recorded only while the approver holds the request's claim … approve the request again" (409) | The approval took longer than its 5-minute claim, so it was not recorded (someone else could have claimed it meanwhile) | Approve again. This is safe: a change already made in WSO2 Cloud is not made twice |
| "You cannot approve a request you raised" or "a requester cannot approve or reject their own request" (403) | The approver raised the request, with this or another of their company email addresses (the same name before the @ counts as the same person) | Ask another approver |
| "This organization was not found in the US/EU region. Check the region." on the upgrade page | The org is not in the chosen region, so no subscriptions load and nothing can be raised | Pick the other region. If that differs from Salesforce, a warning says so; a customer upgrade then corrects Salesforce |
| Customer upgrade refused: no active subscription (`wso2_cloud_no_subscription`) | The Salesforce account has no active opportunity | Check the account ID in Salesforce. If the customer has not paid, raise an internal upgrade instead |
| Customer upgrade refused: project taken (`wso2_cloud_project_taken`) | Another org is already linked to that Salesforce project, or another org's customer upgrade naming it is pending or not linked yet | Pick the right project, or have the Salesforce team fix the old link. If another org's request holds it, settle that request first (approve or cancel it, or retry its link) |
| "The organization's Salesforce record is already linked to another project" (409) | The org's own Salesforce record names a different project, so the link would be refused. Checked when raising and again when approving; nothing changed in WSO2 Cloud | Check the record in Salesforce. Pick that project, or have the Salesforce team correct the record |
| "The organization's Salesforce record is under another account that has an active subscription" (409) | The org's record is under a different paying account, which the link never moves from. Nothing changed in WSO2 Cloud | Check which account is right. If it is this one, have the Salesforce team move the record, then raise the upgrade again |
| A customer upgrade is pending although nothing failed | The person who raised it does not have the WSO2 Cloud approver role (or admin), so it waits for someone who does | An approver: check that the organization is this customer's, then approve it |
| The upgrade page says the organization already has a pending upgrade | An upgrade of the org was raised earlier, or a customer upgrade could not be applied and was left pending | Open the request from the link: approve it again (after fixing the cause) or cancel it |
| "Customer" cannot be chosen on the upgrade page | Salesforce is not connected in this environment | DevOps: check entity-service's `SALES_ENTITY_*` settings. Meanwhile only internal upgrades can be raised |
| A lock, unlock, disable, enable or delete approval is refused, or does nothing | WSO2 Cloud has no API for these yet. The request page says so | Nothing to fix. Do it in WSO2 Cloud by hand if it is urgent |

## Salesforce link after a customer upgrade

The request page shows "The upgrade was applied, but linking the organization in Salesforce failed", with the
reason and a **Retry** button. Retrying needs the approver role.

| Reason shown | Do |
|---|---|
| Record is under another account that has an active subscription (`ORG_OTHER_ACCOUNT`) | Check which account is right. If it is the request's account, move the Organization record in Salesforce, then Retry |
| Org already linked to another project (`ORG_HAS_PROJECT`) or project already linked to another org (`PROJECT_HAS_ORG`) | Check both in Salesforce, remove the wrong link, then Retry |
| Project is not one of the account's (`PROJECT_OTHER_ACCOUNT`, `PROJECT_NOT_FOUND`) | Salesforce team: fix the project's account, or check the request named the right project. Then Retry |
| Salesforce has no such account (`ACCOUNT_NOT_FOUND`) | The account ID is wrong. Salesforce team: link the org by hand |
| Another record has this handle (`HANDLE_TAKEN`) | Salesforce team: find the duplicate Organization record and remove or fix it, then Retry |
| Not allowed to write to Salesforce | DevOps or the Salesforce team: check entity-service's Sales Entity client access, then Retry |
| Could not be reached, or was interrupted | Retry later |

## Finding orgs and names

| You see | It means | Do |
|---|---|---|
| "No WSO2 Cloud organization has the handle …" | The Directory API only finds an exact handle, not a part of it, a name or an email | Check the spelling, or search by the org's ID |
| Search says more than one organization has the handle (409) | The handle is not unique across regions | Search by the org's ID |
| "Too many lookups" or 429 | One person passed the lookup limit (default 30 a minute, 2000 a day). WSO2 Cloud's Directory API allows only 600 a minute for everyone together | Wait for the time shown. If people often hit it, DevOps can change `WSO2_CLOUD_DIRECTORY_LIMIT_PER_MINUTE` / `_PER_DAY`. The limit counts per backend copy, so with N copies set it to about 30 divided by N |
| A request shows the org's ID with "not available" in place of its handle | The Directory API is down, not set up for that region, or busy | Nothing is lost: requests store only IDs. Check again later; if it lasts, ask the WSO2 Cloud team |

## Monthly active users (MAU)

| You see | It means | Do |
|---|---|---|
| "Updated N days ago" in orange under the MAU numbers | The nightly job (csm-scheduled-tasks, `wso2_cloud_mau`, 02:00 UTC) has not stored new counts for over two days | Look for its failure email or log. Common causes: the Moesif key is missing or expired, or Moesif is down. Once fixed, the next run recomputes this month and last month |
| The job fails with organizations left out of a month | More orgs than one Moesif query returns | DevOps: raise `WSO2_CLOUD_MAU_PARTITIONS` (or `WSO2_CLOUD_MAU_MAX_ORGS`). The job stores nothing for a partial month, so no wrong numbers are shown |
| "No MAU recorded yet" for every org | The job has never stored a month | Check that `WSO2_CLOUD_MAU_ENABLED=true` and `WSO2_CLOUD_MAU_DRY_RUN=false` are set and the Moesif key is present |
| "No MAU recorded yet" for one org only | Nobody used that org's console in the months counted | Nothing to fix |

## AI credits

| You see | It means | Do |
|---|---|---|
| "Not available in the US/EU region yet" (404) | WSO2 Cloud's billing has no AI credit numbers in that region | Nothing to fix here. Try the other region, or ask the WSO2 Cloud team when it arrives |
| The list says WSO2 Cloud is not connected, or billing could not answer (503) | Same as "not connected" above, or billing is down | See the first upgrade entry, or try again later |
| "Too many" billing reads (429, `wso2_cloud_billing_rate_limited`) | One person loaded billing data (AI credits, subscriptions) more than the limit (default 60 a minute, 2000 a day). Every such read writes an audit row in WSO2 Cloud | Wait for the time shown. If people often hit it, DevOps can change `WSO2_CLOUD_BILLING_READ_LIMIT_PER_MINUTE` / `_PER_DAY`, counted per backend copy |
