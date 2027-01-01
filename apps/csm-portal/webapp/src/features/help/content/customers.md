# Customers

Customers is where you look up an account or a project directly, rather than arriving at one
through a case or dashboard widget. It has two tabs: **Accounts** and **Projects**.

If you hold the viewer role and aren't a CS engineer or admin, **Customers** in the sidebar opens a
dropdown with **Accounts**, **Projects** and **Customer Health**, the account health dashboard.
Everyone else finds Customer Health as its own entry near the bottom of the sidebar.

## Accounts

The Accounts tab lists every customer account, searchable by account name or Salesforce ID.
Clicking a row opens that account's detail page, which shows:

- **Overview**: tier, region, Salesforce ID, the account's Account Manager, Renewal Account
  Manager, and Technical Owner, its CRE/SRE team assignment, activation and deactivation
  dates, and whether the AI chat assistant and Smart KB suggestions are enabled for this
  account.
- **Projects**: every project tied to this account (an account can have several), with each
  project's key, subscription type, and end date. Click through to a project's own detail page
  from here.

An account with a deactivation date in the past is flagged with a **Deactivated** chip next to
its name.

## Projects

The Projects tab lists every project across all accounts, searchable by project name, project
key, or subscription type. A project is tied to a subscription, and its row shows its closure
state and start/end dates. **Filters** narrow it by project state, onboarding status, onboarding
owner, the account's region, and the onboarding dates; the onboarding owner and region can also
be shown as columns.

Opening a project takes you to its detail page, with these tabs:

- **Overview**: project key, closure state, subscription type, a link back to the owning
  account, Salesforce ID, and the created/updated/start/end dates. An **Onboarding Owner**
  field appears here too, but only for onboarding-enabled projects — it names the onboarding
  consultant assigned to the project. It's absent for projects with no onboarding engagement.
  Only users with the onboarding lead role (and admins) can edit the onboarding status and
  owner, using the pencil next to the status; the owner must be an internal user.
- **Onboarding**: the onboarding status and owner plus four dates (onboarding start, go-live
  plan, go-live, and onboarding expiry). Everyone can read it; only onboarding leads and admins
  see **Edit**. Dates are calendar days, can't be cleared once set, and the plan, go-live and
  expiry dates can't be earlier than the start date.
- **Deployments**: see below.
- **Project contacts**: see below.
- **Work items**: cases, service requests, and other work items filed against this project.

From a project's detail page, the **Create** menu lets you file a new case, service request
(managed-cloud and Cloud Support projects), engagement, or security report already scoped to this project,
so it can't end up filed against the wrong one.

### Deployments

A deployment is an environment within a project (for example, a production or staging
environment), each with its own type, description, and the products deployed to it. The
Deployments tab lists a project's deployments and lets you create one, edit its details, or
deactivate it. Deactivating a deployment marks it inactive rather than deleting it.

Opening a deployment shows its deployed products and attachments:

- **Deployed products**: create, edit, or deactivate a product deployed to that
  environment. Editing a deployed product has two tabs, each saving independently:
  **Details** (cores, TPS, description), saved with a **Save changes** action, and
  **Update History**, where each add, edit (of the latest entry), or delete of a
  version-update entry (update level, date, and optional details) saves immediately.
- **Attachments**: upload, list, edit the name/description of, download, or delete
  documents attached to the deployment.

### Project contacts

The Project contacts tab lists the people registered on a project (name, email, roles, and
registration state), plus an **Access** column showing whether each row actually grants that
person visibility into the project's cases in the customer portal, not just whether they're
listed. The column shows one of these:

- **Has access**: the person has completed registration and their address matches.
- **Not registered**: the contact record is linked, but they haven't completed sign-in yet.
- **No access** (or **Orphaned**), with a reason underneath: either the invite never completed
  (no linked contact record), or the row was invited under an address that doesn't match its
  linked contact's own. Both are worth chasing directly, since either one means that person
  can't see any of this project's cases.
- **Integration user**: an account used by an integration, not a person. It never registers and
  never gets an invitation, so there is nothing to chase.

#### Roles

Access to a project comes from being registered on it: the **Access** column doesn't look at
roles. The role chips say what else the person is:

- **Portal User** is the everyday role. It is also the one that lets a customer answer a change
  request approval or review.
- **Security User** marks a security contact.
- **Lead** and **Business Contact** mark those roles. Business Contact is set in Salesforce only.
- **Admin** lets a customer manage the project's contacts in the customer portal. It shows when
  the person has the Admin role on this project or holds admin rights for their account, which
  being made Admin on one project is enough to give.
- **System User** marks an integration user.

In Salesforce, the roles the portal reads are Portal user, Security Contact, Lead, Admin and
Business Contact. Business Owner, Business Promoter, Business Detractor, Technical Owner,
Technical Champion and Technical Detractor are ignored: they add no role here.

#### Invitations and changes

Contacts are managed in Salesforce, or by a customer admin in the customer portal.

- **Sending an invitation again**: this tab has no resend button. A customer admin can resend
  from user management in the customer portal while the person is invited or re-invited, at
  most once every 5 minutes. If they don't see a resend action, or for anyone else, resend from
  Salesforce.
- **Same person, new email address**: change the email on their existing contact in Salesforce.
  They are invited again at the new address and sign in with it, as long as invitation sending
  is switched on. If another user already has that address, Salesforce still accepts the edit
  but the portal refuses to apply it, so the two keep different addresses until both records
  are corrected. Check the new address is free before you make the change.
- **A different person replacing someone**: deactivate the old membership and invite the new
  person as a new contact. Don't reuse the old contact by changing its email, or the new person
  inherits the old person's record.

This tab is a per-project list. To look up what access a *specific person* has across all
their projects, or to dig into their contact record in more detail, see the **People & project
access** Help topic.
