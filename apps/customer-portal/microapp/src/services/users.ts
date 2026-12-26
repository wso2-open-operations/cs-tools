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

import type {
  CreateContactRequestDto,
  EditContactRequestDto,
  EditMeDto,
  Me,
  MeDto,
  Role,
  User,
  UserDto,
  ValidateContactRequestDto,
  ValidateContactResponseDto,
  UsersDto,
} from "@src/types";
import { mutationOptions, queryOptions } from "@tanstack/react-query";
import apiClient from "@src/services/apiClient";
import { toApiError } from "@utils/ApiError";

import {
  PROJECT_USERS_ENDPOINT,
  PROJECT_USERS_VALIDATION_ENDPOINT,
  PROJECT_MEMBERSHIP_ENDPOINT,
  USERS_ME_ENDPOINT,
} from "@config/endpoints";
import { stripStaffNameMarker } from "@utils/staffNameMarker";

const getMe = async (): Promise<Me> => {
  const response = (await apiClient.get<MeDto>(USERS_ME_ENDPOINT)).data;
  return toMe(response);
};

const getUsers = async (id: string): Promise<User[]> => {
  const response = (await apiClient.get<UsersDto>(PROJECT_USERS_ENDPOINT(id))).data;
  return response.map(toUser);
};

const createContact = async (id: string, body: CreateContactRequestDto): Promise<void> => {
  try {
    await apiClient.post(PROJECT_USERS_ENDPOINT(id), body);
  } catch (error) {
    throw toApiError(error, "Failed to invite user. Please try again.");
  }
};

const validateContact = async (id: string, body: ValidateContactRequestDto): Promise<ValidateContactResponseDto> => {
  try {
    return (await apiClient.post<ValidateContactResponseDto>(PROJECT_USERS_VALIDATION_ENDPOINT(id), body)).data;
  } catch (error) {
    throw toApiError(error, "Email validation failed. Please try again.");
  }
};

// Legacy rows have no membershipId, so the deprecated email path route is the only way to address them.
// It puts the email in the URL; it exists only for those rows and can be deleted once the backend
// returns membershipId for every contact.
const legacyContactEndpoint = (projectId: string, email: string) =>
  `${PROJECT_USERS_ENDPOINT(projectId)}/${encodeURIComponent(email)}`;

const deleteContact = async (id: string, email: string, membershipId?: string): Promise<void> => {
  try {
    await apiClient.delete(
      membershipId ? PROJECT_MEMBERSHIP_ENDPOINT(id, membershipId) : legacyContactEndpoint(id, email),
    );
  } catch (error) {
    throw toApiError(error, "Failed to delete user. Please try again.");
  }
};

const editContact = async (
  id: string,
  email: string,
  body: EditContactRequestDto,
  membershipId?: string,
): Promise<void> => {
  try {
    await apiClient.patch(
      membershipId ? PROJECT_MEMBERSHIP_ENDPOINT(id, membershipId) : legacyContactEndpoint(id, email),
      body,
    );
  } catch (error) {
    throw toApiError(error, "Failed to edit user. Please try again.");
  }
};

const editMe = async (body: Partial<EditMeDto>): Promise<Partial<EditMeDto>> => {
  const response = await apiClient.patch(USERS_ME_ENDPOINT, body);
  return response.data;
};

/* Mappers */
function toMe(dto: MeDto): Me {
  return {
    id: dto.id,
    email: dto.email,
    firstName: stripStaffNameMarker(dto.firstName),
    lastName: stripStaffNameMarker(dto.lastName),
    phoneNumber: dto.phoneNumber ?? undefined,
    timezone: dto.timeZone ?? undefined,
    roles: dto.roles,
    isReadOnly: dto.isReadOnly ?? false,
    contactProjectIds: dto.contactProjectIds ?? [],
  };
}

function toUser(dto: UserDto): User {
  const roles: Role[] = [];
  if (dto.isCsAdmin) roles.push("Admin User");
  if (dto.isCsIntegrationUser) roles.push("System User");
  if (dto.isSecurityContact) roles.push("Security User");
  if (dto.isPortalUser ?? !dto.isCsIntegrationUser) roles.push("Portal User");

  return {
    id: dto.id,
    email: dto.email,
    firstName: stripStaffNameMarker(dto.firstName),
    lastName: stripStaffNameMarker(dto.lastName),
    // System/integration users never go through the human registration flow, so
    // membershipStatus stays INVITED indefinitely even though the account is fully active.
    status: dto.isCsIntegrationUser || dto.membershipStatus === "REGISTERED" ? "registered" : "invited",
    roles: roles,
    membershipId: dto.membershipId,
    lastActive: new Date(), // TODO: Replace this placeholder with actual last active date from backend when available
  };
}

/* Query Options */
export const users = {
  me: () => queryOptions({ queryKey: ["me"], queryFn: getMe }),

  editMe: () =>
    mutationOptions({
      mutationFn: (body: Partial<EditMeDto>) => editMe(body),
    }),

  all: (projectId: string) => queryOptions({ queryKey: ["users", projectId], queryFn: () => getUsers(projectId) }),

  create: (projectId: string) =>
    mutationOptions({
      mutationFn: (body: CreateContactRequestDto) => createContact(projectId, body),
    }),

  validate: (projectId: string) =>
    mutationOptions({
      mutationFn: (body: ValidateContactRequestDto) => validateContact(projectId, body),
    }),

  edit: (projectId: string, email: string, membershipId?: string) =>
    mutationOptions({
      mutationFn: (body: EditContactRequestDto) => editContact(projectId, email, body, membershipId),
    }),

  delete: (projectId: string, email: string, membershipId?: string) =>
    mutationOptions({
      mutationFn: () => deleteContact(projectId, email, membershipId),
    }),
};
