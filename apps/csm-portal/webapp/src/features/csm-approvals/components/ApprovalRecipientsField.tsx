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

import { Box, Button, Stack, TextField, Typography } from "@wso2/oxygen-ui";
import { useState, type JSX } from "react";
import AsyncEntityMultiSelect from "@components/AsyncEntityMultiSelect";
import { useInfiniteUserSearch, type UserSearchOption } from "@features/csm-cases/api/useUserSearch";
import { extraRecipientProblem, MAX_EXTRA_RECIPIENTS } from "@features/csm-approvals/utils/approvalRecipients";

/**
 * The internal users list, searched as the dropdown is typed into and scrolled
 * (the next page loads at the end of the list). Stable at module level, as
 * AsyncEntityMultiSelect needs.
 */
function useInternalUserSearch(query: string, enabled: boolean) {
  const { users, isFetching, isError, hasNextPage, isFetchingNextPage, fetchNextPage } = useInfiniteUserSearch(
    query,
    enabled,
    { userTypes: ["internal"], active: true },
  );
  return { data: users, isFetching, isError, hasNextPage, isFetchingNextPage, fetchNextPage };
}

const getEmail = (user: UserSearchOption): string => user.email;
const getName = (user: UserSearchOption): string => `${user.name} (${user.email})`;

interface ApprovalRecipientsFieldProps {
  /** Email addresses added so far. */
  value: string[];
  onChange: (next: string[]) => void;
  disabled?: boolean;
}

/**
 * Lets whoever sends something for approval also email more people about it,
 * beyond the approvers: pick from the internal users (loaded as they scroll),
 * or type a company address that is not in the list.
 */
export default function ApprovalRecipientsField({ value, onChange, disabled }: ApprovalRecipientsFieldProps): JSX.Element {
  const [typed, setTyped] = useState("");
  const [problem, setProblem] = useState("");

  const addTyped = (): void => {
    const trimmed = typed.trim();
    const why = extraRecipientProblem(trimmed, value);
    if (why) {
      setProblem(why);
      return;
    }
    onChange([...value, trimmed]);
    setTyped("");
    setProblem("");
  };

  return (
    <Stack spacing={1.5}>
      <AsyncEntityMultiSelect<UserSearchOption>
        id="approval-extra-recipients"
        label="Also notify"
        placeholder="Search internal users…"
        values={value}
        onChange={(next) => {
          // Removing is always allowed; adding past the limit is not.
          if (next.length > value.length && next.length > MAX_EXTRA_RECIPIENTS) {
            setProblem(`You can add at most ${MAX_EXTRA_RECIPIENTS} more people.`);
            return;
          }
          setProblem("");
          onChange(next);
        }}
        disabled={disabled}
        useSearch={useInternalUserSearch}
        getId={getEmail}
        getLabel={getName}
        helperText="They get the same email as the approvers."
      />
      <Box sx={{ display: "flex", gap: 1, alignItems: "flex-start" }}>
        <TextField
          size="small"
          fullWidth
          label="Not in the list? Add an email"
          placeholder="name@wso2.com or name@choreolabs.com"
          value={typed}
          disabled={disabled}
          error={problem !== ""}
          helperText={problem || undefined}
          onChange={(event) => {
            setTyped(event.target.value);
            setProblem("");
          }}
          onKeyDown={(event) => {
            if (event.key === "Enter") {
              event.preventDefault();
              addTyped();
            }
          }}
        />
        <Button variant="outlined" size="medium" onClick={addTyped} disabled={disabled || typed.trim() === ""} sx={{ mt: 0.25 }}>
          Add
        </Button>
      </Box>
      <Typography variant="caption" color="text.secondary">
        Only company addresses (@wso2.com or @choreolabs.com) can be added.
      </Typography>
    </Stack>
  );
}
