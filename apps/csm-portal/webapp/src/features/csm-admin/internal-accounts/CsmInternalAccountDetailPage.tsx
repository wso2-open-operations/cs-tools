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
  Dialog,
  DialogActions,
  DialogContent,
  DialogTitle,
  Skeleton,
  Stack,
  Table,
  TableBody,
  TableCell,
  TableContainer,
  TableHead,
  TableRow,
  TextField,
  Typography,
} from "@wso2/oxygen-ui";
import { ArrowLeft, Plus } from "@wso2/oxygen-ui-icons-react";
import { useState, type FormEvent, type JSX } from "react";
import { useNavigate, useParams } from "react-router";
import QueryErrorState from "@components/QueryErrorState";
import { useGetAccount } from "@features/csm-accounts/api/useGetAccount";
import { useAccountProjects } from "@features/csm-accounts/api/useAccountProjects";
import { useCreateInternalProject } from "@features/csm-admin/internal-accounts/useInternalAccounts";

function formatDate(value?: string | null): string {
  if (!value) return "—";
  const d = new Date(value);
  return Number.isNaN(d.getTime())
    ? value
    : d.toLocaleDateString("en-US", { year: "numeric", month: "short", day: "numeric" });
}

function CreateProjectDialog({
  accountId,
  onClose,
  onCreated,
}: {
  accountId: string;
  onClose: () => void;
  onCreated: (projectId: string) => void;
}): JSX.Element {
  const [name, setName] = useState("");
  const [key, setKey] = useState("");
  const { mutate, isPending, error } = useCreateInternalProject(accountId);
  const submit = (e: FormEvent): void => {
    e.preventDefault();
    mutate(
      { name: name.trim(), key: key.trim() },
      { onSuccess: (project) => onCreated(project.id) },
    );
  };
  return (
    <Dialog open onClose={isPending ? undefined : onClose} maxWidth="xs" fullWidth>
      <Box component="form" onSubmit={submit}>
        <DialogTitle>Add project</DialogTitle>
        <DialogContent dividers>
          <Stack spacing={2}>
            <Typography variant="body2" color="text.secondary">
              An Internal App Support project. A Production deployment is created with it.
            </Typography>
            {error && (
              <Alert severity="error">
                {error.message || "Failed to create the project."}
              </Alert>
            )}
            <TextField
              label="Project name"
              value={name}
              onChange={(e) => setName(e.target.value)}
              disabled={isPending}
              autoFocus
              required
            />
            {/* Fixed: this page only makes Internal App Support projects. */}
            <TextField
              label="Project type"
              value="Internal App Support"
              disabled
            />
            <TextField
              label="Project key"
              value={key}
              onChange={(e) => setKey(e.target.value)}
              disabled={isPending}
              helperText="2 to 50 letters, digits or hyphens."
              required
            />
          </Stack>
        </DialogContent>
        <DialogActions>
          <Button onClick={onClose} disabled={isPending}>
            Cancel
          </Button>
          <Button
            type="submit"
            variant="contained"
            disabled={isPending || name.trim() === "" || key.trim().length < 2}
          >
            Add project
          </Button>
        </DialogActions>
      </Box>
    </Dialog>
  );
}

/** One internal account: its Internal App Support projects, and a way to add another. */
export default function CsmInternalAccountDetailPage(): JSX.Element {
  const { accountId = "" } = useParams<{ accountId: string }>();
  const navigate = useNavigate();
  const [adding, setAdding] = useState(false);
  const account = useGetAccount(accountId);
  const projects = useAccountProjects(accountId);
  const rows = projects.data?.projects ?? [];

  return (
    <Stack spacing={2}>
      <Button
        variant="text"
        size="small"
        startIcon={<ArrowLeft size={16} />}
        onClick={() => navigate("/admin/internal-accounts")}
        sx={{ alignSelf: "flex-start" }}
      >
        Internal accounts
      </Button>

      {account.isError ? (
        <QueryErrorState
          message={account.error instanceof Error && account.error.message.trim() ? account.error.message : "Failed to load the account."}
          error={account.error}
          onRetry={() => void account.refetch()}
        />
      ) : account.isLoading ? (
        <Skeleton variant="text" width={240} height={40} />
      ) : account.data === null ? (
        <Alert severity="warning">This account was not found.</Alert>
      ) : (
        <Stack direction="row" alignItems="center" justifyContent="space-between">
          <Box>
            <Typography variant="h5">{account.data?.name}</Typography>
            <Typography variant="body2" color="text.secondary">
              Internal account, no Salesforce record
            </Typography>
          </Box>
          <Button variant="contained" startIcon={<Plus size={16} />} onClick={() => setAdding(true)}>
            Add project
          </Button>
        </Stack>
      )}

      <Typography variant="h6">Projects</Typography>
      {projects.isError ? (
        <QueryErrorState
          message={projects.error instanceof Error && projects.error.message.trim() ? projects.error.message : "Failed to load the projects."}
          error={projects.error}
          onRetry={() => void projects.refetch()}
        />
      ) : projects.isLoading ? (
        <Skeleton variant="rounded" height={160} />
      ) : (
        <TableContainer>
          <Table size="small">
            <TableHead>
              <TableRow>
                <TableCell>Name</TableCell>
                <TableCell>Key</TableCell>
                <TableCell>Created</TableCell>
              </TableRow>
            </TableHead>
            <TableBody>
              {rows.length === 0 && (
                <TableRow>
                  <TableCell colSpan={3}>
                    <Typography variant="body2" color="text.secondary">
                      No projects yet. Add one to give people access to it.
                    </Typography>
                  </TableCell>
                </TableRow>
              )}
              {rows.map((project) => (
                <TableRow
                  key={project.id}
                  hover
                  sx={{ cursor: "pointer" }}
                  onClick={() =>
                    navigate(`/admin/internal-accounts/${accountId}/projects/${project.id}`)
                  }
                >
                  <TableCell>{project.name}</TableCell>
                  <TableCell>{project.key}</TableCell>
                  <TableCell>{formatDate(project.createdOn)}</TableCell>
                </TableRow>
              ))}
            </TableBody>
          </Table>
        </TableContainer>
      )}

      {adding && (
        <CreateProjectDialog
          accountId={accountId}
          onClose={() => setAdding(false)}
          onCreated={(projectId) => {
            setAdding(false);
            navigate(`/admin/internal-accounts/${accountId}/projects/${projectId}`);
          }}
        />
      )}
    </Stack>
  );
}
