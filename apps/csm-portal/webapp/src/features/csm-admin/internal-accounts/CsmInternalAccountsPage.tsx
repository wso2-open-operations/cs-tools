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
  Dialog,
  DialogActions,
  DialogContent,
  DialogTitle,
  FormControlLabel,
  Skeleton,
  Stack,
  Table,
  TableBody,
  TableCell,
  TableContainer,
  TableHead,
  TablePagination,
  TableRow,
  TextField,
  Typography,
} from "@wso2/oxygen-ui";
import { Plus } from "@wso2/oxygen-ui-icons-react";
import { useState, type FormEvent, type JSX } from "react";
import { useNavigate } from "react-router";
import QueryErrorState from "@components/QueryErrorState";
import { useDebouncedValue } from "@hooks/useDebouncedValue";
import {
  useCreateInternalAccount,
  useInternalAccountList,
} from "@features/csm-admin/internal-accounts/useInternalAccounts";

const ROWS_PER_PAGE_OPTIONS = [10, 20, 50];

function formatDate(value?: string | null): string {
  if (!value) return "—";
  const d = new Date(value);
  return Number.isNaN(d.getTime())
    ? value
    : d.toLocaleDateString("en-US", { year: "numeric", month: "short", day: "numeric" });
}

function CreateAccountDialog({
  onClose,
  onCreated,
}: {
  onClose: () => void;
  onCreated: (accountId: string) => void;
}): JSX.Element {
  const [name, setName] = useState("");
  const { mutate, isPending, error } = useCreateInternalAccount();
  const submit = (e: FormEvent): void => {
    e.preventDefault();
    mutate({ name: name.trim() }, { onSuccess: (account) => onCreated(account.id) });
  };
  return (
    <Dialog open onClose={isPending ? undefined : onClose} maxWidth="xs" fullWidth>
      <Box component="form" onSubmit={submit}>
        <DialogTitle>Create internal account</DialogTitle>
        <DialogContent dividers>
          <Stack spacing={2}>
            <Typography variant="body2" color="text.secondary">
              An account with no Salesforce record. Its name must be different from
              every other internal account.
            </Typography>
            {error && (
              <Alert severity="error">
                {error.message || "Failed to create the account."}
              </Alert>
            )}
            <TextField
              label="Account name"
              value={name}
              onChange={(e) => setName(e.target.value)}
              disabled={isPending}
              autoFocus
              required
            />
            {/* Always checked and not editable: this page only makes internal accounts. */}
            <FormControlLabel
              control={<Checkbox checked disabled />}
              label="Internal account"
            />
          </Stack>
        </DialogContent>
        <DialogActions>
          <Button onClick={onClose} disabled={isPending}>
            Cancel
          </Button>
          <Button type="submit" variant="contained" disabled={isPending || name.trim() === ""}>
            Create account
          </Button>
        </DialogActions>
      </Box>
    </Dialog>
  );
}

/** The internal accounts (no Salesforce record): the first screen of the admin setup, one account leads to its projects. */
export default function CsmInternalAccountsPage(): JSX.Element {
  const navigate = useNavigate();
  const [search, setSearch] = useState("");
  const [page, setPage] = useState(0);
  const [rowsPerPage, setRowsPerPage] = useState(20);
  const [creating, setCreating] = useState(false);
  const debouncedSearch = useDebouncedValue(search, 300);
  const { data, isLoading, isError, error, refetch } = useInternalAccountList(
    debouncedSearch,
    page * rowsPerPage,
    rowsPerPage,
  );
  const accounts = data?.accounts ?? [];

  return (
    <Stack spacing={2}>
      <Stack direction="row" spacing={2} alignItems="center" justifyContent="space-between">
        <TextField
          size="small"
          placeholder="Search accounts"
          value={search}
          onChange={(e) => {
            setSearch(e.target.value);
            setPage(0);
          }}
          sx={{ width: 320 }}
        />
        <Button variant="contained" startIcon={<Plus size={16} />} onClick={() => setCreating(true)}>
          Create account
        </Button>
      </Stack>

      {isError ? (
        <QueryErrorState
          message={error instanceof Error && error.message.trim() ? error.message : "Failed to load internal accounts."}
          error={error}
          onRetry={() => void refetch()}
        />
      ) : isLoading ? (
        <Skeleton variant="rounded" height={200} />
      ) : (
        <TableContainer>
          <Table size="small">
            <TableHead>
              <TableRow>
                <TableCell>Name</TableCell>
                <TableCell>Activated</TableCell>
              </TableRow>
            </TableHead>
            <TableBody>
              {accounts.length === 0 && (
                <TableRow>
                  <TableCell colSpan={2}>
                    <Typography variant="body2" color="text.secondary">
                      {debouncedSearch.trim() === ""
                        ? "No internal accounts yet. Create the first one."
                        : "No internal account matches."}
                    </Typography>
                  </TableCell>
                </TableRow>
              )}
              {accounts.map((account) => (
                <TableRow
                  key={account.id}
                  hover
                  sx={{ cursor: "pointer" }}
                  onClick={() => navigate(`/admin/internal-accounts/${account.id}`)}
                >
                  <TableCell>{account.name}</TableCell>
                  <TableCell>{formatDate(account.activationDate)}</TableCell>
                </TableRow>
              ))}
            </TableBody>
          </Table>
          <TablePagination
            component="div"
            count={data?.total ?? 0}
            page={page}
            onPageChange={(_, next) => setPage(next)}
            rowsPerPage={rowsPerPage}
            rowsPerPageOptions={ROWS_PER_PAGE_OPTIONS}
            onRowsPerPageChange={(e) => {
              setRowsPerPage(Number(e.target.value));
              setPage(0);
            }}
          />
        </TableContainer>
      )}

      {creating && (
        <CreateAccountDialog
          onClose={() => setCreating(false)}
          onCreated={(id) => {
            setCreating(false);
            navigate(`/admin/internal-accounts/${id}`);
          }}
        />
      )}
    </Stack>
  );
}
