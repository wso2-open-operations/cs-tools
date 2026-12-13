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

import {
  Alert,
  Box,
  Button,
  Checkbox,
  FormControlLabel,
  Paper,
  Stack,
  TextField,
  Typography,
} from "@wso2/oxygen-ui";
import { useState, type FormEvent, type JSX } from "react";
import {
  useCreateInternalAccount,
  useCreateInternalProject,
  useInviteInternalContact,
} from "@features/csm-admin/internal-accounts/useInternalAccounts";
import { isPlausibleEmail } from "@features/csm-users/utils/isPlausibleEmail";

const UUID_RE =
  /^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$/i;

function Section({
  title,
  hint,
  children,
}: {
  title: string;
  hint: string;
  children: JSX.Element;
}): JSX.Element {
  return (
    <Paper variant="outlined" sx={{ p: 2.5 }}>
      <Typography variant="h6">{title}</Typography>
      <Typography variant="body2" color="text.secondary" sx={{ mb: 2 }}>
        {hint}
      </Typography>
      {children}
    </Paper>
  );
}

function CreateAccountSection({
  onCreated,
}: {
  onCreated: (id: string) => void;
}): JSX.Element {
  const [name, setName] = useState("");
  const { mutate, isPending, error, data } = useCreateInternalAccount();
  const submit = (e: FormEvent): void => {
    e.preventDefault();
    mutate(
      { name: name.trim() },
      { onSuccess: (account) => onCreated(account.id) },
    );
  };
  return (
    <Section title="1. Account" hint="An account with no Salesforce record.">
      <Box component="form" onSubmit={submit}>
        <Stack spacing={2}>
          {error && (
            <Alert severity="error">
              {error.message || "Failed to create the account."}
            </Alert>
          )}
          {data && <Alert severity="success">Created account {data.id}</Alert>}
          <TextField
            label="Account name"
            value={name}
            onChange={(e) => setName(e.target.value)}
            disabled={isPending}
            required
          />
          <Button
            type="submit"
            variant="contained"
            disabled={isPending || name.trim() === ""}
            sx={{ alignSelf: "flex-start" }}
          >
            Create account
          </Button>
        </Stack>
      </Box>
    </Section>
  );
}

function CreateProjectSection({
  accountId,
  onAccountIdChange,
  onCreated,
}: {
  accountId: string;
  onAccountIdChange: (id: string) => void;
  onCreated: (id: string) => void;
}): JSX.Element {
  const [name, setName] = useState("");
  const [key, setKey] = useState("");
  const { mutate, isPending, error, data } = useCreateInternalProject(
    accountId.trim(),
  );
  const submit = (e: FormEvent): void => {
    e.preventDefault();
    mutate(
      { name: name.trim(), key: key.trim() },
      { onSuccess: (project) => onCreated(project.id) },
    );
  };
  const ready =
    UUID_RE.test(accountId.trim()) &&
    name.trim() !== "" &&
    key.trim().length >= 2;
  return (
    <Section
      title="2. Project"
      hint="An Internal App Support project. A Production deployment is created with it."
    >
      <Box component="form" onSubmit={submit}>
        <Stack spacing={2}>
          {error && (
            <Alert severity="error">
              {error.message || "Failed to create the project."}
            </Alert>
          )}
          {data && (
            <Alert severity="success">
              Created project {data.key} ({data.id})
            </Alert>
          )}
          <TextField
            label="Account id"
            value={accountId}
            onChange={(e) => onAccountIdChange(e.target.value)}
            disabled={isPending}
            required
          />
          <TextField
            label="Project name"
            value={name}
            onChange={(e) => setName(e.target.value)}
            disabled={isPending}
            required
          />
          <TextField
            label="Project key"
            value={key}
            onChange={(e) => setKey(e.target.value)}
            disabled={isPending}
            helperText="2 to 50 letters, digits or hyphens."
            required
          />
          <Button
            type="submit"
            variant="contained"
            disabled={isPending || !ready}
            sx={{ alignSelf: "flex-start" }}
          >
            Create project
          </Button>
        </Stack>
      </Box>
    </Section>
  );
}

function InviteSection({
  projectId,
  onProjectIdChange,
}: {
  projectId: string;
  onProjectIdChange: (id: string) => void;
}): JSX.Element {
  const [email, setEmail] = useState("");
  const [isAdmin, setIsAdmin] = useState(false);
  const { mutate, isPending, error, isSuccess, reset } =
    useInviteInternalContact(projectId.trim());
  const submit = (e: FormEvent): void => {
    e.preventDefault();
    mutate(
      {
        email: email.trim(),
        roles: isAdmin ? ["Portal user", "Admin"] : ["Portal user"],
      },
      { onSuccess: () => setEmail("") },
    );
  };
  const ready =
    UUID_RE.test(projectId.trim()) && isPlausibleEmail(email.trim());
  return (
    <Section
      title="3. Invite"
      hint="Only addresses in the allowed internal domains are accepted. Nothing goes to Salesforce."
    >
      <Box component="form" onSubmit={submit}>
        <Stack spacing={2}>
          {error && (
            <Alert severity="error">
              {error.message || "Failed to send the invitation."}
            </Alert>
          )}
          {isSuccess && <Alert severity="success">Invitation sent.</Alert>}
          <TextField
            label="Project id"
            value={projectId}
            onChange={(e) => onProjectIdChange(e.target.value)}
            disabled={isPending}
            required
          />
          <TextField
            label="Email"
            type="email"
            value={email}
            onChange={(e) => {
              setEmail(e.target.value);
              if (isSuccess) reset();
            }}
            disabled={isPending}
            required
          />
          <FormControlLabel
            control={
              <Checkbox
                checked={isAdmin}
                onChange={(e) => setIsAdmin(e.target.checked)}
                disabled={isPending}
              />
            }
            label="Also an admin of this project"
          />
          <Button
            type="submit"
            variant="contained"
            disabled={isPending || !ready}
            sx={{ alignSelf: "flex-start" }}
          >
            Send invitation
          </Button>
        </Stack>
      </Box>
    </Section>
  );
}

/** Admin setup for accounts and projects that have no Salesforce record, one step after the other. */
export default function CsmInternalAccountsPage(): JSX.Element {
  const [accountId, setAccountId] = useState("");
  const [projectId, setProjectId] = useState("");
  return (
    <Stack spacing={3} sx={{ maxWidth: 720 }}>
      <CreateAccountSection onCreated={setAccountId} />
      <CreateProjectSection
        accountId={accountId}
        onAccountIdChange={setAccountId}
        onCreated={setProjectId}
      />
      <InviteSection projectId={projectId} onProjectIdChange={setProjectId} />
    </Stack>
  );
}
