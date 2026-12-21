// Copyright (c) 2026 WSO2 LLC. (https://www.wso2.com).
//
// WSO2 LLC. licenses this file to you under the Apache License,
// Version 2.0 (the "License"); you may not use this file except
// in compliance with the License. You may obtain a copy of the License at
//
// http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing,
// software distributed under the License is distributed on an
// "AS IS" BASIS, WITHOUT WARRANTIES OR CONDITIONS OF ANY
// KIND, either express or implied. See the License for the
// specific language governing permissions and limitations
// under the License.

import {
  CREATE_FORM_ATTACHMENT_LIMIT_MESSAGE,
  createFormAttachmentsFull,
} from "@config/attachmentLimitsConfig";
import { Autocomplete, Box, Button, Chip, TextField, Typography } from "@wso2/oxygen-ui";
import { CircleCheck } from "@wso2/oxygen-ui-icons-react";
import {
  useState,
  useMemo,
  useCallback,
  useEffect,
  useRef,
  type FormEvent,
  type JSX,
} from "react";
import {
  useNavigate,
  useParams,
  useLocation,
  useSearchParams,
} from "react-router";
import { useQueryClient } from "@tanstack/react-query";
import { usePostProjectDeploymentsSearchInfinite } from "@api/usePostProjectDeploymentsSearch";
import type { ProductCategory, ProjectDeploymentItem } from "@features/project-details/types/deployments";
import {
  extractDeploymentProducts,
  usePostDeploymentProductsSearchAll,
  usePostDeploymentProductsSearchInfinite,
} from "@features/project-details/api/usePostDeploymentProductsSearch";
import { useAuthApiClient } from "@/hooks/useAuthApiClient";
import { useSearchCatalogs } from "@features/operations/api/useSearchCatalogs";
import { useGetCatalogItemVariables } from "@features/operations/api/useGetCatalogItemVariables";
import { usePostCase } from "@features/operations/api/usePostCase";
import useGetProjectDetails from "@api/useGetProjectDetails";
import useGetProjectFeatures from "@api/useGetProjectFeatures";
import { useLoader } from "@context/linear-loader/LoaderContext";
import { useErrorBanner } from "@context/error-banner/ErrorBannerContext";
import { useSuccessBanner } from "@context/success-banner/SuccessBannerContext";
import {
  getFirstEmptyRequiredField,
  isContextField,
  isDescriptionField,
  isDateTimeField,
} from "@features/operations/utils/serviceRequestValidation";
import { datetimeLocalWallTimeToUtcMs } from "@features/support/utils/support";
import { isEligibleWatcher, isRegisteredContact } from "@features/support/utils/watchList";
import { resolveDisplayTimeZone } from "@utils/dateTime";
import useGetUserDetails from "@features/settings/api/useGetUserDetails";
import useGetProjectContacts from "@features/settings/api/useGetProjectContacts";
import {
  getBaseDeploymentOptions,
  getBaseProductOptions,
  isServiceRequestProduct,
  resolveDeploymentMatch,
  resolveProductId,
} from "@features/support/utils/caseCreation";
import {
  refreshCaseQueriesAfterCreation,
  triggerPostCreationApiCalls,
} from "@features/operations/utils/caseRefresh";
import {
  filterDeploymentsForCaseCreation,
  getProjectPermissions,
  shouldRestrictToPrimaryProductionDeployments,
} from "@utils/permission";
import { htmlToPlainText } from "@features/support/utils/richTextEditor";
import type { CreateServiceRequestPayload } from "@features/operations/types/serviceRequests";
import CatalogSelector from "@features/operations/components/service-requests/CatalogSelector";
import VariableFormFields from "@features/operations/components/service-requests/VariableFormFields";
import UploadAttachmentModal from "@features/support/components/case-details/attachments-tab/UploadAttachmentModal";
import { CaseCreationHeader } from "@features/support/components/case-creation-layout/header/CaseCreationHeader";
import { BasicInformationSection } from "@features/support/components/case-creation-layout/form-sections/basic-information-section/BasicInformationSection";
import { CaseType } from "@features/support/constants/supportConstants";
import { useStoredAttachmentUpload } from "@api/useStoredAttachments";
import { useLogger } from "@hooks/useLogger";
import { useInlineImageUploads } from "@features/support/hooks/useInlineImageUploads";
import { joinStaffName } from "@utils/staffNameMarker";
import {
  uploadServiceRequestAttachments,
  ATTACHMENT_UPLOAD_WAIT_MS,
} from "@features/operations/utils/serviceRequestAttachments";

function getCreateServiceRequestLoadingState(
  isProjectLoading: boolean,
  isDeploymentsLoading: boolean,
  projectId: string | undefined,
): boolean {
  if (!projectId) {
    return true;
  }
  if (isProjectLoading || isDeploymentsLoading) {
    return true;
  }
  return false;
}

function getCreateServiceRequestValidationError(params: {
  projectId: string | undefined;
  deploymentMatchExists: boolean;
  productId: string;
  selectedCatalogId: string;
  selectedCatalogItemId: string;
  firstEmptyRequiredField: string | null;
}): string | null {
  const {
    projectId,
    deploymentMatchExists,
    productId,
    selectedCatalogId,
    selectedCatalogItemId,
    firstEmptyRequiredField,
  } = params;

  if (!projectId) return "Missing project context.";
  if (!deploymentMatchExists) return "Please select a deployment type.";
  if (!productId) return "Please select a product version.";
  if (!selectedCatalogId || !selectedCatalogItemId) {
    return "Please select a request type (catalog item).";
  }
  if (firstEmptyRequiredField) {
    return `Please fill in the required field: ${firstEmptyRequiredField}`;
  }
  return null;
}

function getServiceRequestTitleLengthError(
  variables: Array<{ id: string; questionText?: string }> | undefined,
  variableValues: Record<string, string>,
): string | null {
  if (!variables?.length) {
    return null;
  }
  const titleField = variables.find(
    (variable) =>
      (variable.questionText ?? "")
        .replace(/^\s*\*?\s*/, "")
        .trim()
        .toLowerCase() === "title",
  );
  if (!titleField) {
    return null;
  }
  const plainTitle = htmlToPlainText(variableValues[titleField.id] ?? "").trim();
  if (plainTitle.length > 160) {
    return "Title must be 160 characters or fewer.";
  }
  return null;
}

function getCanSubmitServiceRequest(params: {
  projectId: string | undefined;
  selectedDeploymentId: string;
  productId: string;
  selectedCatalogId: string;
  selectedCatalogItemId: string;
  isCreatePending: boolean;
}): boolean {
  const {
    projectId,
    selectedDeploymentId,
    productId,
    selectedCatalogId,
    selectedCatalogItemId,
    isCreatePending,
  } = params;

  if (
    !projectId ||
    !selectedDeploymentId ||
    !productId ||
    !selectedCatalogId ||
    !selectedCatalogItemId
  ) {
    return false;
  }
  if (isCreatePending) {
    return false;
  }
  return true;
}

/**
 * CreateServiceRequestPage - multi-step form to create a service request.
 * Flow: Select Deployment -> Select Product -> Select Catalog Item -> Fill Variables -> Submit.
 *
 * @returns {JSX.Element} The Create Service Request page.
 */
export default function CreateServiceRequestPage(): JSX.Element {
  const navigate = useNavigate();
  const location = useLocation();
  const [searchParams] = useSearchParams();
  const { projectId } = useParams<{ projectId: string }>();
  const basePath = location.pathname.includes("/operations/")
    ? "operations"
    : "support";
  const { showLoader, hideLoader } = useLoader();
  const { showError } = useErrorBanner();
  const { showSuccess } = useSuccessBanner();
  const queryClient = useQueryClient();
  const authFetch = useAuthApiClient();
  const logger = useLogger();
  const { upload: storedUpload } = useStoredAttachmentUpload();
  const { data: userDetails } = useGetUserDetails();
  const userTimeZone = userDetails?.timeZone?.trim() || resolveDisplayTimeZone();

  const [deployment, setDeployment] = useState("");
  const [product, setProduct] = useState("");
  const [selectedCatalogId, setSelectedCatalogId] = useState("");
  const [selectedCatalogItemId, setSelectedCatalogItemId] = useState("");
  const [variableValues, setVariableValues] = useState<Record<string, string>>(
    {},
  );
  type AttachmentItem = { id: string; file: File };
  const [attachments, setAttachments] = useState<AttachmentItem[]>([]);
  const attachmentNamesRef = useRef<Map<string, string>>(new Map());
  const attachmentIdCounterRef = useRef(0);
  const requestDetailsSectionRef = useRef<HTMLDivElement>(null);
  const [isAttachmentModalOpen, setIsAttachmentModalOpen] = useState(false);
  const [isNavigatingAfterCreate, setIsNavigatingAfterCreate] = useState(false);
  const [isUploadingAttachments, setIsUploadingAttachments] = useState(false);
  // The user's own edits to the watch list; null until they change it, so the
  // pre-filled default below applies (and follows contacts that load late).
  const [watchListEdit, setWatchList] = useState<string[] | null>(null);

  const { data: projectDetails, isLoading: isProjectLoading } =
    useGetProjectDetails(projectId || "");
  const { data: projectFeatures, isLoading: isFeaturesLoading } =
    useGetProjectFeatures(projectId || "");
  const srPermissions = useMemo(
    () =>
      getProjectPermissions(projectDetails?.type?.label, {
        projectFeatures,
      }),
    [projectDetails?.type?.label, projectFeatures],
  );
  const hasSR = srPermissions.hasSR;
  const deploymentsQuery = usePostProjectDeploymentsSearchInfinite(
    projectId || "",
    {
      pageSize: 10,
      enabled: !!projectId && !isProjectLoading && !isFeaturesLoading && hasSR,
    },
  );
  const allProjectDeployments = useMemo(
    () =>
      deploymentsQuery.data?.pages.flatMap((p) => p.deployments ?? []) ?? [],
    [deploymentsQuery.data],
  );
  const isPrimaryProductionOnly = shouldRestrictToPrimaryProductionDeployments(
    projectDetails?.type?.label,
    projectFeatures,
  );
  const projectDeployments = useMemo(
    () =>
      filterDeploymentsForCaseCreation(
        allProjectDeployments,
        projectDetails?.type?.label,
        projectFeatures,
      ),
    [allProjectDeployments, projectDetails?.type?.label, projectFeatures],
  );
  const isDeploymentsLoading = deploymentsQuery.isLoading;

  const prefill = useMemo(() => {
    const depId = searchParams.get("deploymentId")?.trim() ?? "";
    const prodId = searchParams.get("productId")?.trim() ?? "";
    if (!depId || !projectDeployments.length)
      return { deploymentLabel: "", productId: "" };
    const dep = projectDeployments.find(
      (d: ProjectDeploymentItem) => d.id === depId,
    );
    const deploymentLabel = dep?.name?.trim() || dep?.type?.label?.trim() || "";
    return { deploymentLabel, productId: prodId };
  }, [searchParams, projectDeployments]);

  const effectiveDeployment = deployment || prefill.deploymentLabel || "";

  const baseDeploymentOptions = getBaseDeploymentOptions(projectDeployments);
  const selectedDeploymentMatch = useMemo(
    () =>
      resolveDeploymentMatch(
        effectiveDeployment,
        projectDeployments,
        undefined,
      ),
    [effectiveDeployment, projectDeployments],
  );
  const selectedDeploymentId = selectedDeploymentMatch?.id ?? "";

  const srProductCategories = (projectFeatures?.srProductCategories ?? undefined) as ProductCategory[] | undefined;
  // A category restriction is a client-side exclusion (the server deliberately
  // still returns NULL-category products — see filterDeploymentProductsByCategory),
  // so lazy, scroll-triggered pagination can strand eligible products on a later
  // page: a fetched page made entirely of NULL-category products filters down to
  // an empty, unscrollable menu while more pages remain. usePostDeploymentProductsSearchAll
  // fetches every page up front instead, which is safe here since a restricted
  // deployment's eligible product set is small; the plain, unrestricted infinite
  // hook (the common case) keeps its lazy pagination unchanged.
  const hasProductCategoryRestriction =
    !!srProductCategories && srProductCategories.length > 0;
  const deploymentProductsQuery = usePostDeploymentProductsSearchInfinite(
    selectedDeploymentId,
    {
      pageSize: 10,
      enabled: !!selectedDeploymentId && !hasProductCategoryRestriction,
    },
  );
  const deploymentProductsAllQuery = usePostDeploymentProductsSearchAll(
    selectedDeploymentId,
    {
      pageSize: 50,
      enabled: !!selectedDeploymentId && hasProductCategoryRestriction,
      request: hasProductCategoryRestriction
        ? { filters: { productCategories: srProductCategories } }
        : undefined,
    },
  );
  const deploymentProductsLoading = hasProductCategoryRestriction
    ? deploymentProductsAllQuery.isLoading
    : deploymentProductsQuery.isLoading;
  const deploymentProductsData = useMemo(() => {
    if (hasProductCategoryRestriction) {
      return deploymentProductsAllQuery.data ?? [];
    }
    return (
      deploymentProductsQuery.data?.pages.flatMap((p) =>
        extractDeploymentProducts(p),
      ) ?? []
    );
  }, [
    hasProductCategoryRestriction,
    deploymentProductsAllQuery.data,
    deploymentProductsQuery.data,
  ]);

  const allDeploymentProducts = useMemo(
    () =>
      (deploymentProductsData ?? []).filter((item) =>
        isServiceRequestProduct(item, srProductCategories),
      ),
    [deploymentProductsData, srProductCategories],
  );

  // The product picked on the Deployments tab arrives by id. It is used only
  // while its own deployment is selected and the form lists it, so the field
  // never shows a bare id: not for a product the project's rules leave out,
  // and not after the user picks another deployment.
  const prefillDeploymentId = searchParams.get("deploymentId")?.trim() ?? "";
  const isPrefilledProductListed =
    !!prefill.productId &&
    selectedDeploymentId === prefillDeploymentId &&
    allDeploymentProducts.some((item) => item.id === prefill.productId);
  const effectiveProduct =
    product || (isPrefilledProductListed ? prefill.productId : "");
  const baseProductOptions = getBaseProductOptions(allDeploymentProducts);
  const sortedProductOptions = useMemo(
    () =>
      [...baseProductOptions].sort((a, b) =>
        a.label.localeCompare(b.label, undefined, { numeric: true }),
      ),
    [baseProductOptions],
  );

  const productId = resolveProductId(effectiveProduct, allDeploymentProducts);
  const { data: catalogsData, isLoading: isCatalogsLoading } =
    useSearchCatalogs(productId);
  const { data: variablesData, isLoading: isVariablesLoading } =
    useGetCatalogItemVariables(selectedCatalogId, selectedCatalogItemId);

  const selectedCatalogItemLabel = useMemo(() => {
    if (!selectedCatalogId || !selectedCatalogItemId || !catalogsData?.catalogs)
      return undefined;
    const catalog = catalogsData.catalogs.find(
      (c) => c.id === selectedCatalogId,
    );
    const item = catalog?.catalogItems?.find(
      (i) => i.id === selectedCatalogItemId,
    );
    return item?.label;
  }, [catalogsData, selectedCatalogId, selectedCatalogItemId]);

  const { data: contactsData, isLoading: isContactsLoading, isError: isContactsError } = useGetProjectContacts(projectId || "");
  const contactOptions = useMemo(
    () =>
      (contactsData ?? []).filter(isRegisteredContact).map((c) => ({
        label: joinStaffName(c.firstName, c.lastName) || c.email,
        value: c.email,
      })),
    [contactsData],
  );

  // Pre-fill the watch list the way the create-case form does: the creator and
  // the project's eligible (registered) contacts, so the customer team is
  // notified without having to add themselves. The user can still edit it.
  const defaultWatchList = useMemo(() => {
    const eligible = (contactsData ?? []).filter(isEligibleWatcher).map((c) => c.email);
    const registered = new Set(contactOptions.map((o) => o.value));
    const creator = userDetails?.email;
    return Array.from(
      new Set([...(creator && registered.has(creator) ? [creator] : []), ...eligible]),
    );
  }, [contactsData, contactOptions, userDetails?.email]);
  const watchList = watchListEdit ?? defaultWatchList;

  const { mutateAsync: postCase, isPending: isCreatePending } = usePostCase();
  // Images in the description stay local previews until submit, when they are
  // uploaded to the project before the service request is created.
  const inlineImages = useInlineImageUploads({ projectId });

  const isInitialLoading = getCreateServiceRequestLoadingState(
    isProjectLoading,
    isDeploymentsLoading,
    projectId,
  );
  useEffect(() => {
    if (isInitialLoading) {
      showLoader();
    } else {
      hideLoader();
    }
    return () => hideLoader();
  }, [isInitialLoading, showLoader, hideLoader]);

  const handleDeploymentChange = useCallback((value: string) => {
    setDeployment(value);
    setProduct("");
    setSelectedCatalogId("");
    setSelectedCatalogItemId("");
    setVariableValues({});
    setAttachments([]);
  }, []);

  useEffect(() => {
    const depId = searchParams.get("deploymentId")?.trim();
    if (!depId) return;
    if (allProjectDeployments.some((d) => d.id === depId)) return;
    if (deploymentsQuery.hasNextPage && !deploymentsQuery.isFetchingNextPage) {
      void deploymentsQuery.fetchNextPage();
    }
  }, [searchParams, allProjectDeployments, deploymentsQuery]);

  // Restricted mode filters client-side, so the permitted deployment may sit on a
  // later page. Keep paging until one shows up or the pages run out.
  useEffect(() => {
    if (!isPrimaryProductionOnly || projectDeployments.length > 0) return;
    if (deploymentsQuery.hasNextPage && !deploymentsQuery.isFetchingNextPage) {
      void deploymentsQuery.fetchNextPage();
    }
  }, [isPrimaryProductionOnly, projectDeployments.length, deploymentsQuery]);

  // Without a category restriction products load ten at a time, so the product
  // picked on the Deployments tab may sit on a later page. Keep paging until it
  // shows up or the pages run out; until then the field stays empty.
  useEffect(() => {
    if (!prefill.productId || product) return;
    if (selectedDeploymentId !== prefillDeploymentId) return;
    if (deploymentProductsData.some((item) => item.id === prefill.productId)) {
      return;
    }
    if (
      deploymentProductsQuery.hasNextPage &&
      !deploymentProductsQuery.isFetchingNextPage
    ) {
      void deploymentProductsQuery.fetchNextPage();
    }
  }, [
    prefill.productId,
    product,
    selectedDeploymentId,
    prefillDeploymentId,
    deploymentProductsData,
    deploymentProductsQuery,
  ]);

  // For Cloud Support / Cloud Evaluation Support: auto-pick the first primary
  // production deployment so the hidden field still resolves to a valid value.
  useEffect(() => {
    if (!isPrimaryProductionOnly) return;
    if (!baseDeploymentOptions.length) return;
    const first = baseDeploymentOptions[0];
    if (!first) return;
    // eslint-disable-next-line react-hooks/set-state-in-effect -- keep deployment aligned with restricted mode options
    setDeployment((prev) =>
      baseDeploymentOptions.includes(prev) ? prev : first,
    );
  }, [isPrimaryProductionOnly, baseDeploymentOptions]);

  const handleProductChange = useCallback((value: string) => {
    setProduct(value);
    setSelectedCatalogId("");
    setSelectedCatalogItemId("");
    setVariableValues({});
    setAttachments([]);
  }, []);

  const handleSelectCatalogItem = useCallback(
    (catalogId: string, catalogItemId: string) => {
      setSelectedCatalogId(catalogId);
      setSelectedCatalogItemId(catalogItemId);
      setVariableValues({});
      setAttachments([]);
    },
    [],
  );

  useEffect(() => {
    if (selectedCatalogItemId) {
      requestDetailsSectionRef.current?.scrollIntoView({
        behavior: "smooth",
        block: "start",
      });
    }
  }, [selectedCatalogItemId]);

  const handleVariableChange = useCallback(
    (variableId: string, value: string) => {
      setVariableValues((prev) => ({ ...prev, [variableId]: value }));
    },
    [],
  );

  const handleAttachmentClick = () => {
    // A create form takes one attachment: say so instead of opening a picker
    // whose file would be refused.
    if (createFormAttachmentsFull(attachments.length)) {
      showError(CREATE_FORM_ATTACHMENT_LIMIT_MESSAGE);
      return;
    }
    setIsAttachmentModalOpen(true);
  };

  const handleSelectAttachment = (file: File, attachmentName?: string) => {
    setAttachments((prev) => {
      const sig = `${file.name}-${file.size}-${file.lastModified}`;
      if (
        prev.some(
          (a) => `${a.file.name}-${a.file.size}-${a.file.lastModified}` === sig,
        )
      )
        return prev;
      if (createFormAttachmentsFull(prev.length)) return prev;
      const id = `att-${++attachmentIdCounterRef.current}-${Date.now()}`;
      if (attachmentName?.trim())
        attachmentNamesRef.current.set(id, attachmentName.trim());
      return [...prev, { id, file }];
    });
  };

  const handleAttachmentRemove = (index: number) => {
    setAttachments((prev) => {
      const item = prev[index];
      if (item) attachmentNamesRef.current.delete(item.id);
      return prev.filter((_, i) => i !== index);
    });
  };

  const handleBack = () => {
    if (isCreatePending || isNavigatingAfterCreate) return;
    const returnTo = (location.state as { returnTo?: string } | null)?.returnTo;
    if (returnTo) {
      navigate(returnTo);
      return;
    }
    navigate(-1);
  };

  const handleSubmit = async (e: FormEvent) => {
    e.preventDefault();
    if (isNavigatingAfterCreate || inlineImages.isUploadingImages) return;

    // The deployment and product the form shows, which may come from the
    // Deployments tab's link without the user touching either field.
    const deploymentMatch = resolveDeploymentMatch(
      effectiveDeployment,
      projectDeployments,
      undefined,
    );

    const variables = variablesData?.variables ?? [];
    const contextValues = {
      projectDisplay: projectDetails?.name ?? "",
      deploymentDisplay: effectiveDeployment,
      productDisplay:
        sortedProductOptions.find((p) => p.id === effectiveProduct)?.label ??
        "",
    };
    const firstEmpty = getFirstEmptyRequiredField(
      variables,
      contextValues,
      variableValues,
    );
    const titleLengthError = getServiceRequestTitleLengthError(
      variables,
      variableValues,
    );

    const validationError = getCreateServiceRequestValidationError({
      projectId,
      deploymentMatchExists: !!deploymentMatch,
      productId,
      selectedCatalogId,
      selectedCatalogItemId,
      firstEmptyRequiredField: firstEmpty,
    });
    if (validationError) {
      showError(validationError);
      return;
    }
    if (titleLengthError) {
      return;
    }
    if (!projectId || !deploymentMatch) {
      return;
    }

    // The description's images go first: the request carries `/<id>`
    // references to them. If one fails nothing is created and the form keeps
    // its content; images that did upload are not sent again on a retry.
    const descriptionValues: Record<string, string> = {};
    for (const v of variables) {
      if (isContextField(v.questionText ?? "")) continue;
      if (!isDescriptionField(v.questionText ?? "")) continue;
      const imageUpload = await inlineImages.uploadImages(
        variableValues[v.id] ?? "",
      );
      if (!imageUpload.ok) {
        showError(
          `${imageUpload.message} The service request was not created; try again.`,
        );
        return;
      }
      descriptionValues[v.id] = imageUpload.html;
    }

    const variablePayload = variables
      .filter((v) => !isContextField(v.questionText ?? ""))
      .map((v) => {
        const raw = variableValues[v.id] ?? "";
        let value: string;
        if (isDescriptionField(v.questionText ?? "")) {
          value = (descriptionValues[v.id] ?? raw).trim();
        } else if (isDateTimeField(v) && raw.trim()) {
          const utcMs = datetimeLocalWallTimeToUtcMs(raw.trim(), userTimeZone);
          value = utcMs != null ? new Date(utcMs).toISOString() : raw.trim();
        } else {
          value = htmlToPlainText(raw).trim();
        }
        return { id: v.id, value };
      })
      .filter((v) => v.value !== "");

    const payload: CreateServiceRequestPayload = {
      type: "service_request",
      projectId,
      deploymentId: deploymentMatch.id,
      deployedProductId: productId,
      catalogId: selectedCatalogId,
      catalogItemId: selectedCatalogItemId,
      variables: variablePayload,
      ...(watchList.length > 0 && { watchList }),
    };

    setIsNavigatingAfterCreate(true);
    try {
      const data = await postCase(payload);
      const srNumber = (data as { number?: string }).number;

      if (attachments.length > 0) {
        setIsUploadingAttachments(true);
        const uploadPromise = uploadServiceRequestAttachments({
          caseId: data.id,
          attachments,
          attachmentNames: attachmentNamesRef.current,
          uploadAttachment: storedUpload.mutateAsync,
          logger,
        });
        const timedOut = await Promise.race([
          uploadPromise.then(() => false),
          new Promise<boolean>((resolve) =>
            setTimeout(() => resolve(true), ATTACHMENT_UPLOAD_WAIT_MS),
          ),
        ]);
        if (timedOut) {
          void uploadPromise.then((failed) => {
            if (failed.length > 0) {
              showError(
                `The service request was created, but these files failed to upload: ${failed.join(", ")}. You can add them from the Attachments tab.`,
              );
            }
          });
        } else {
          const failed = await uploadPromise;
          if (failed.length > 0) {
            showError(
              `The service request was created, but these files failed to upload: ${failed.join(", ")}. You can add them from the Attachments tab.`,
            );
          }
        }
      }

      setIsUploadingAttachments(false);

      if (projectId) {
        await triggerPostCreationApiCalls(
          authFetch,
          projectId,
          CaseType.SERVICE_REQUEST,
        );
        await refreshCaseQueriesAfterCreation(
          queryClient,
          projectId,
          CaseType.SERVICE_REQUEST,
        );
      }

      navigate(
        `/projects/${projectId}/${basePath}/service-requests/${data.id}`,
      );
      showSuccess(
        srNumber
          ? `Service request ${srNumber} created successfully`
          : "Service request created successfully",
      );
    } catch (error) {
      setIsNavigatingAfterCreate(false);
      setIsUploadingAttachments(false);
      const msg =
        error instanceof Error && error.message.trim()
          ? error.message.trim()
          : "We couldn't create your service request. Please try again.";
      showError(msg);
    }
  };

  const projectDisplay = projectDetails?.name ?? "";
  const isProductDropdownDisabled =
    !selectedDeploymentId || deploymentProductsLoading;
  const canSubmit = getCanSubmitServiceRequest({
    projectId,
    selectedDeploymentId,
    productId,
    selectedCatalogId,
    selectedCatalogItemId,
    isCreatePending:
      isCreatePending ||
      isNavigatingAfterCreate ||
      // Hold submit until the contacts load so the pre-filled watchers are not dropped.
      (!!projectId && isContactsLoading) ||
      inlineImages.isUploadingImages,
  });

  if (
    !isProjectLoading &&
    !isFeaturesLoading &&
    projectDetails &&
    !srPermissions.hasSR
  ) {
    return (
      <Box sx={{ width: "100%", pt: 0, position: "relative", p: 3 }}>
        <CaseCreationHeader
          onBack={handleBack}
          hideAiChip
          backLabel="Back"
          title="New Service Request"
          subtitle="Service requests are not available for this project"
        />
        <Typography variant="body2" color="text.secondary" sx={{ mt: 2 }}>
          Service requests are not available for this project type.
        </Typography>
      </Box>
    );
  }

  return (
    <Box sx={{ width: "100%", pt: 0, position: "relative" }}>
      <CaseCreationHeader
        onBack={handleBack}
        hideAiChip
        backLabel="Back"
        title="New Service Request"
        subtitle="Select deployment, product, and request type, then complete the required fields"
      />

      <Box
        component="form"
        onSubmit={handleSubmit}
        sx={{ display: "flex", flexDirection: "column", gap: 3 }}
      >
        <BasicInformationSection
          project={projectDisplay}
          product={effectiveProduct}
          setProduct={handleProductChange}
          deployment={effectiveDeployment}
          setDeployment={handleDeploymentChange}
          productOptionList={sortedProductOptions}
          isProductAutoDetected={false}
          isDeploymentAutoDetected={false}
          isRelatedCaseMode
          hideDeploymentField={isPrimaryProductionOnly}
          metadata={{ deploymentTypes: baseDeploymentOptions }}
          isDeploymentLoading={isProjectLoading || isDeploymentsLoading}
          isProductDropdownDisabled={isProductDropdownDisabled}
          isProductLoading={
            (isPrimaryProductionOnly &&
              projectDeployments.length === 0 &&
              (deploymentsQuery.isLoading ||
                deploymentsQuery.isFetchingNextPage ||
                !!deploymentsQuery.hasNextPage)) ||
            (!!selectedDeploymentId && deploymentProductsLoading)
          }
          onLoadMoreDeployments={() => {
            if (
              deploymentsQuery.hasNextPage &&
              !deploymentsQuery.isFetchingNextPage
            ) {
              void deploymentsQuery.fetchNextPage();
            }
          }}
          hasMoreDeployments={!!deploymentsQuery.hasNextPage}
          isFetchingMoreDeployments={deploymentsQuery.isFetchingNextPage}
          onLoadMoreProducts={() => {
            if (
              !hasProductCategoryRestriction &&
              deploymentProductsQuery.hasNextPage &&
              !deploymentProductsQuery.isFetchingNextPage
            ) {
              void deploymentProductsQuery.fetchNextPage();
            }
          }}
          hasMoreProducts={
            !hasProductCategoryRestriction && !!deploymentProductsQuery.hasNextPage
          }
          isFetchingMoreProducts={
            !hasProductCategoryRestriction &&
            deploymentProductsQuery.isFetchingNextPage
          }
          projectTypeLabel={projectDetails?.type?.label}
        >
          <Autocomplete
            multiple
            loading={isContactsLoading}
            loadingText="Loading..."
            options={contactOptions}
            getOptionLabel={(option) => option.label}
            value={contactOptions.filter((o) => watchList.includes(o.value))}
            onChange={(_event, newValue) => {
              setWatchList(newValue.map((o) => o.value));
            }}
            isOptionEqualToValue={(option, val) => option.value === val.value}
            renderTags={(tagValue, getTagProps) =>
              tagValue.map((option, index) => {
                const { key, ...tagProps } = getTagProps({ index });
                return (
                  <Chip key={key} label={option.label} size="small" {...tagProps} />
                );
              })
            }
            renderInput={(params) => (
              <TextField
                {...params}
                label="Watch List"
                placeholder="Add watchers..."
                size="small"
                error={isContactsError}
                helperText={isContactsError ? "Could not load users. Please refresh and try again." : undefined}
              />
            )}
          />
        </BasicInformationSection>

        {!!productId && (
          <CatalogSelector
            catalogs={catalogsData?.catalogs}
            isLoading={isCatalogsLoading}
            selectedCatalogId={selectedCatalogId}
            selectedCatalogItemId={selectedCatalogItemId}
            onSelectCatalogItem={handleSelectCatalogItem}
          />
        )}

        {!!selectedCatalogId && !!selectedCatalogItemId && (
          <div ref={requestDetailsSectionRef}>
            <VariableFormFields
              variables={variablesData?.variables}
              isLoading={isVariablesLoading}
              values={variableValues}
              onChange={handleVariableChange}
              selectedRequestTypeLabel={selectedCatalogItemLabel}
              contextValues={{
                projectDisplay: projectDisplay,
                deploymentDisplay: effectiveDeployment,
                productDisplay:
                  sortedProductOptions.find((p) => p.id === effectiveProduct)
                    ?.label ?? "",
              }}
              attachments={attachments}
              onAttachmentClick={handleAttachmentClick}
              onAttachmentRemove={handleAttachmentRemove}
              userTimeZone={userTimeZone}
              onImageUpload={inlineImages.onImageUpload}
            />
          </div>
        )}

        <UploadAttachmentModal
          open={isAttachmentModalOpen}
          onClose={() => setIsAttachmentModalOpen(false)}
          onSelect={handleSelectAttachment}
        />

        <Box sx={{ display: "flex", justifyContent: "flex-end", gap: 1.5 }}>
          <Button
            variant="outlined"
            color="inherit"
            onClick={handleBack}
            disabled={isCreatePending || isNavigatingAfterCreate}
          >
            Cancel
          </Button>
          <Button
            type="submit"
            variant="contained"
            color="primary"
            startIcon={<CircleCheck size={18} />}
            disabled={!canSubmit || isInitialLoading || deploymentProductsLoading}
          >
            {inlineImages.isUploadingImages || isUploadingAttachments || isCreatePending
              ? "Creating..."
              : isNavigatingAfterCreate
                ? "Opening request..."
                : "Create Service Request"}
          </Button>
        </Box>
      </Box>
    </Box>
  );
}
