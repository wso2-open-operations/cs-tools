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
  Box,
  IconButton,
  InputAdornment,
  LinearProgress,
  Skeleton,
  TextField,
  Typography,
  useMediaQuery,
  useTheme,
} from "@wso2/oxygen-ui";
import { createPortal } from "react-dom";
import { useEffect, useMemo, useRef, useState, type JSX } from "react";
import { useNavigate } from "react-router";
import useInfiniteProjects, {
  flattenProjectPages,
  getTotalRecords,
} from "@api/useGetProjects";
import useGetMetadata from "@api/useGetMetadata";
import { useLogger } from "@hooks/useLogger";
import { useLoader } from "@context/linear-loader/LoaderContext";
import { useDebouncedValue } from "@hooks/useDebouncedValue";
import ProjectViewTabs from "@features/project-hub/components/ProjectViewTabs";
import { useProjectsView } from "@features/project-hub/utils/projectsView";
import ProjectCard from "@features/project-hub/components/ProjectCard";
import ProjectCardSkeleton from "@features/project-hub/components/project-card/ProjectCardSkeleton";
import ServerErrorState from "@components/error/ServerErrorState";
import PartnerGlobalSearch from "@features/project-hub/components/PartnerGlobalSearch";
import UserGlobalSearch from "@features/project-hub/components/UserGlobalSearch";
import useGetUserDetails from "@features/settings/api/useGetUserDetails";
import { hasPartnerAccess } from "@features/settings/constants/settingsConstants";
import { clearLastSelectedProject } from "@features/settings/utils/settingsStorage";
import { ChevronUp, FolderOpen, Search, X } from "@wso2/oxygen-ui-icons-react";
import { normalizeCustomerRoles } from "@hooks/useCustomerPermissions";
import { useAsgardeo } from "@asgardeo/react";
import EmptyIcon from "@components/empty-state/EmptyIcon";
import SearchNoResultsIcon from "@components/empty-state/SearchNoResultsIcon";
import ApiErrorState from "@components/error/ApiErrorState";
import { isForbiddenError, isUnauthorizedError } from "@utils/ApiError";
import AccountSuspendedPage from "@/components/access-control/AccountSuspendedPage";
import {
  PROJECT_HUB_EMPTY_DEFAULT_SUBTITLE,
  PROJECT_HUB_EMPTY_DEFAULT_TITLE,
  PROJECT_HUB_EMPTY_INTERNAL_SUBTITLE,
  PROJECT_HUB_EMPTY_INTERNAL_TITLE,
  PROJECT_HUB_EMPTY_SEARCH_SUBTITLE,
  PROJECT_HUB_EMPTY_SEARCH_TITLE,
  PROJECT_HUB_ERROR_DETAIL,
  PROJECT_HUB_ERROR_SUBTITLE,
  PROJECT_HUB_ERROR_TITLE,
  PROJECT_HUB_PROJECTS_PAGE_SIZE,
  PROJECT_HUB_REDIRECT_LOADER_MESSAGE,
  PROJECT_HUB_SEARCH_DEBOUNCE_MS,
  PROJECT_HUB_SEARCH_PLACEHOLDER,
} from "@features/project-hub/constants/projectHubConstants";
import { ProjectHubContentView } from "@features/project-hub/types/projectHub";
import { ProjectClosureState } from "@/types/permission";
import {
  resolveProjectHubContentView,
  resolveProjectHubHeaderSubtitle,
  resolveProjectHubHeaderTitle,
  shouldHideProjectHubHeaderBlock,
  shouldShowProjectHubSearchBar,
} from "@features/project-hub/utils/projectHub";

/**
 * ProjectHub component: the view tabs (internal users only) above the project list.
 *
 * @returns {JSX.Element} The ProjectHub component.
 */
export default function ProjectHub(): JSX.Element {
  return (
    <>
      <ProjectHubContent />
    </>
  );
}

function ProjectHubContent(): JSX.Element {
  const theme = useTheme();
  const isLgUp = useMediaQuery(theme.breakpoints.up("lg"));
  const isXlUp = useMediaQuery(theme.breakpoints.up("xl"));
  const logger = useLogger();
  const navigate = useNavigate();
  const { showLoader, hideLoader } = useLoader();
  const { isLoading: isAuthLoading } = useAsgardeo();
  useGetMetadata();
  const {
    data: userDetails,
    isLoading: isLoadingUserDetails,
    isPending: isUserDetailsPending,
    isError: isUserDetailsError,
    error: userDetailsError,
    refetch: refetchUserDetails,
  } = useGetUserDetails();
  const { canChoose: canChooseView } = useProjectsView();
  const [searchQuery, setSearchQuery] = useState<string>("");
  const debouncedSearchQuery = useDebouncedValue(
    searchQuery,
    PROJECT_HUB_SEARCH_DEBOUNCE_MS,
  );

  const {
    data,
    error: projectsError,
    isLoading: isProjectsLoading,
    isError: isProjectsError,
    refetch: refetchProjects,
    fetchNextPage,
    hasNextPage,
    isFetchingNextPage,
  } = useInfiniteProjects({
    searchQuery: debouncedSearchQuery || undefined,
    pageSize: PROJECT_HUB_PROJECTS_PAGE_SIZE,
    applyProjectsView: true,
  });

  // The projects query is disabled until /users/me succeeds, so a failed
  // /users/me would otherwise look like an empty project list.
  const isError = isProjectsError || isUserDetailsError;
  // Until /users/me settles (retries included) the projects query is disabled and
  // reports not-loading, which would flash the empty state.
  const isLoading =
    isProjectsLoading || isLoadingUserDetails || Boolean(isUserDetailsPending);
  const error = userDetailsError ?? projectsError;

  const projects = useMemo(() => flattenProjectPages(data), [data]);
  const totalRecords = getTotalRecords(data);

  // Track the unfiltered total separately so the title never shows a search-result count.
  // Render-time setState: React re-renders synchronously in the same pass, no cascading.
  const [cachedTotalProjects, setCachedTotalProjects] = useState(0);
  if (!debouncedSearchQuery && !isLoading && totalRecords !== cachedTotalProjects) {
    setCachedTotalProjects(totalRecords);
  }
  const titleTotalRecords =
    !isLoading && !debouncedSearchQuery ? totalRecords : cachedTotalProjects;

  const [showBackToTop, setShowBackToTop] = useState(false);
  const sentinelRef = useRef<HTMLDivElement>(null);
  const scrollContainerRef = useRef<HTMLDivElement>(null);

  useEffect(() => {
    const checkScrolled = () => {
      let el: HTMLElement | null = scrollContainerRef.current;
      while (el && el !== document.documentElement) {
        if (el.scrollTop > 200) {
          setShowBackToTop(true);
          return;
        }
        el = el.parentElement;
      }
      setShowBackToTop(false);
    };
    document.addEventListener("scroll", checkScrolled, true);
    return () => document.removeEventListener("scroll", checkScrolled, true);
  }, []);

  useEffect(() => {
    const sentinel = sentinelRef.current;
    if (!sentinel) return;
    const observer = new IntersectionObserver(
      ([entry]) => {
        if (entry.isIntersecting && hasNextPage && !isFetchingNextPage) {
          fetchNextPage();
        }
      },
      { root: scrollContainerRef.current, rootMargin: "200px" },
    );
    observer.observe(sentinel);
    return () => observer.disconnect();
  }, [hasNextPage, isFetchingNextPage, fetchNextPage]);

  useEffect(() => {
    const allLoadedAreSuspended =
      projects.length > 0 &&
      debouncedSearchQuery === "" &&
      projects.every((p) => p.closureState === ProjectClosureState.SUSPENDED);
    if (allLoadedAreSuspended && hasNextPage && !isFetchingNextPage) {
      fetchNextPage();
    }
  }, [
    projects,
    debouncedSearchQuery,
    hasNextPage,
    isFetchingNextPage,
    fetchNextPage,
  ]);

  useEffect(() => {
    if (isLoading) {
      showLoader();
      return () => hideLoader();
    }
  }, [isLoading, showLoader, hideLoader]);

  // An internal user outside the staff groups sees only the projects they are
  // a contact of, so an empty list means they have none: point them to the CSM Portal.
  const isInternal =
    !isLoadingUserDetails &&
    !canChooseView &&
    normalizeCustomerRoles(userDetails?.roles).some((r) => r === "internal" || r === "agent");

  const isPartner =
    !isLoadingUserDetails &&
    hasPartnerAccess(userDetails?.roles ?? []);

  const isCheckingAllSuspended =
    !isLoading &&
    !isAuthLoading &&
    !isError &&
    projects.length > 0 &&
    !debouncedSearchQuery &&
    hasNextPage === true &&
    projects.every((p) => p.closureState === ProjectClosureState.SUSPENDED);

  const allProjectsSuspended =
    !isLoading &&
    !isAuthLoading &&
    !isError &&
    projects.length > 0 &&
    debouncedSearchQuery === "" &&
    hasNextPage === false &&
    !isFetchingNextPage &&
    projects.every((p) => p.closureState === ProjectClosureState.SUSPENDED);

  // Staff pick between My and All projects, so they are never sent straight in.
  const isRedirectingToSingleProject =
    !isPartner &&
    !canChooseView &&
    !isLoading &&
    !isAuthLoading &&
    !isError &&
    projects.length === 1 &&
    !searchQuery &&
    !allProjectsSuspended &&
    !isCheckingAllSuspended;

  useEffect(() => {
    if (isRedirectingToSingleProject) {
      navigate(`/projects/${projects[0].id}/dashboard`, { replace: true });
    }
  }, [
    isRedirectingToSingleProject,
    projects,
    isLoading,
    isAuthLoading,
    isError,
    navigate,
    searchQuery,
  ]);

  useEffect(() => {
    if (isError) {
      logger.error("Failed to load projects in ProjectHub");
    }
  }, [isError, logger]);

  useEffect(() => {
    if (projects.length > 0) {
      logger.debug(`${projects.length} projects loaded in ProjectHub`);
    }
  }, [projects.length, logger]);

  // Clear the stored last-selected project so the next login doesn't skip this page.
  useEffect(() => {
    clearLastSelectedProject();
  }, []);

  const hasSearchQuery = Boolean(searchQuery.trim());

  const contentView = useMemo(
    () =>
      resolveProjectHubContentView(
        isRedirectingToSingleProject,
        isAuthLoading,
        isLoading,
        isError,
        projects.length,
        isCheckingAllSuspended,
      ),
    [
      isAuthLoading,
      isCheckingAllSuspended,
      isError,
      isLoading,
      isRedirectingToSingleProject,
      projects.length,
    ],
  );

  // Partner users always see the global search page (projects + cases).
  if (isPartner && !isAuthLoading && !isLoadingUserDetails) {
    return <PartnerGlobalSearch />;
  }

  // Non-partner users with more than one project see the same table-based
  // overview as partners, with per-project stat counts instead of dates.
  const showUserGlobalSearch =
    !isPartner &&
    !isLoading &&
    !isAuthLoading &&
    !isLoadingUserDetails &&
    !isError &&
    !allProjectsSuspended &&
    !isCheckingAllSuspended &&
    projects.length > 1;

  if (showUserGlobalSearch) {
    return (
      <Box sx={{ display: "flex", flex: 1, flexDirection: "column", minHeight: 0, width: "100%" }}>
        <ProjectViewTabs />
        <UserGlobalSearch />
      </Box>
    );
  }

  const showSearchBar = shouldShowProjectHubSearchBar(
    titleTotalRecords,
    searchQuery,
  );
  const hideHeaderBlock = shouldHideProjectHubHeaderBlock(
    isError,
    isLoading,
    isAuthLoading,
    projects.length,
    searchQuery,
  );

  const headerTitle = resolveProjectHubHeaderTitle(titleTotalRecords);
  const headerSubtitle = resolveProjectHubHeaderSubtitle();

  const colsPerRow = isXlUp ? 5 : isLgUp ? 4 : 3;
  // During loading use the cached count so the skeleton mirrors the expected layout.
  const effectiveCount = isLoading ? cachedTotalProjects : projects.length;
  const isCenteredLayout = effectiveCount <= colsPerRow;
  // When effectiveCount is 0 (first-ever load), fill one full row of skeleton cards.
  const displayCount = effectiveCount === 0 ? colsPerRow : effectiveCount;

  const gridSx = isCenteredLayout
    ? {
        display: "grid",
        gridTemplateColumns: {
          xs: `repeat(${Math.min(displayCount, 3)}, minmax(0, 350px))`,
          lg: `repeat(${Math.min(displayCount, 4)}, minmax(0, 350px))`,
          xl: `repeat(${Math.min(displayCount, 5)}, minmax(0, 350px))`,
        },
        justifyContent: "center",
        gap: 3,
        pt: 1,
        pb: 1,
      }
    : {
        display: "grid",
        gridTemplateColumns: {
          xs: "repeat(3, 1fr)",
          lg: "repeat(4, 1fr)",
          xl: "repeat(5, 1fr)",
        },
        gap: 3,
        width: "100%",
        py: 1,
      };

  const GRID_GHOST_COUNT = 5;
  const gridGhostSx = {
    overflow: "hidden",
    height: 0,
    visibility: "hidden",
  } as const;

  const renderMainContent = (): JSX.Element | null => {
    switch (contentView) {
      case ProjectHubContentView.REDIRECT_LOADER:
        return (
          <Box
            sx={{
              height: "100%",
              minHeight: 300,
              display: "flex",
              flexDirection: "column",
              alignItems: "center",
              justifyContent: "center",
              gap: 2,
            }}
          >
            <LinearProgress
              color="warning"
              sx={{ width: "80%", maxWidth: 400, height: 4 }}
            />
            <Typography variant="body2" color="text.secondary">
              {PROJECT_HUB_REDIRECT_LOADER_MESSAGE}
            </Typography>
          </Box>
        );
      case ProjectHubContentView.AUTH_PENDING:
        return null;
      case ProjectHubContentView.LOADING_SKELETONS:
        if (debouncedSearchQuery) {
          return (
            <Box
              sx={{
                display: "grid",
                gridTemplateColumns: {
                  xs: "repeat(3, 1fr)",
                  lg: "repeat(4, 1fr)",
                  xl: "repeat(5, 1fr)",
                },
                gap: 3,
                width: "100%",
                py: 1,
              }}
            >
              {[...Array(colsPerRow)].map((_, i) => (
                <ProjectCardSkeleton key={`skeleton-search-${i}`} />
              ))}
              {[...Array(GRID_GHOST_COUNT)].map((_, i) => (
                <Box
                  key={`ghost-search-${i}`}
                  aria-hidden="true"
                  sx={gridGhostSx}
                />
              ))}
            </Box>
          );
        }
        return (
          <Box
            sx={{
              minHeight: 300,
              display: "flex",
              flexDirection: "column",
              alignItems: "center",
              justifyContent: "center",
              gap: 2,
            }}
          >
            <LinearProgress
              color="inherit"
              sx={{ width: "60%", maxWidth: 400, height: 2 }}
            />
            <Typography variant="body2" color="text.secondary">
              Loading...
            </Typography>
          </Box>
        );
      case ProjectHubContentView.ERROR:
        return (
          <Box
            sx={{
              height: "100%",
              minHeight: 300,
              display: "flex",
              alignItems: "center",
              justifyContent: "center",
              px: 2,
            }}
          >
            {isUnauthorizedError(error) || isForbiddenError(error) ? (
              <ApiErrorState
                error={error}
                fallbackMessage={`${PROJECT_HUB_ERROR_TITLE}\n${PROJECT_HUB_ERROR_SUBTITLE}`}
              />
            ) : (
              <ServerErrorState
                error={error}
                detail={PROJECT_HUB_ERROR_DETAIL}
                onRetry={() => {
                  void (isUserDetailsError ? refetchUserDetails() : refetchProjects());
                }}
              />
            )}
          </Box>
        );
      case ProjectHubContentView.NO_GRID:
        return null;
      case ProjectHubContentView.EMPTY_STATE:
        return (
          <Box
            sx={{
              height: "100%",
              minHeight: 300,
              display: "flex",
              flexDirection: "column",
              alignItems: "center",
              justifyContent: "center",
              gap: 2,
            }}
          >
            {hasSearchQuery ? (
              <SearchNoResultsIcon style={{ width: 200, height: "auto" }} />
            ) : (
              <EmptyIcon />
            )}
            <Typography variant={hasSearchQuery ? "subtitle2" : "h4"}>
              {hasSearchQuery
                ? PROJECT_HUB_EMPTY_SEARCH_TITLE
                : isInternal
                  ? PROJECT_HUB_EMPTY_INTERNAL_TITLE
                  : PROJECT_HUB_EMPTY_DEFAULT_TITLE}
            </Typography>
            <Typography variant="body2" color="text.secondary">
              {hasSearchQuery
                ? PROJECT_HUB_EMPTY_SEARCH_SUBTITLE
                : isInternal
                  ? PROJECT_HUB_EMPTY_INTERNAL_SUBTITLE
                  : PROJECT_HUB_EMPTY_DEFAULT_SUBTITLE}
            </Typography>
          </Box>
        );
      case ProjectHubContentView.PROJECT_LIST: {
        const grid = (
          <Box sx={gridSx}>
            {projects.map((project) => (
              <ProjectCard
                key={project.id}
                id={project.id}
                projectKey={project.key}
                title={project.name}
                date={project.createdOn}
                activeChatsCount={project.activeChatsCount}
                actionRequiredCount={project.actionRequiredCount ?? 0}
                outstandingCount={project.outstandingCount ?? 0}
                closureState={project.closureState}
              />
            ))}
            {isFetchingNextPage && (
              <>
                {[...Array(PROJECT_HUB_PROJECTS_PAGE_SIZE)].map((_, i) => (
                  <ProjectCardSkeleton key={`skeleton-next-${i}`} />
                ))}
                {[...Array(GRID_GHOST_COUNT)].map((_, i) => (
                  <Box
                    key={`ghost-next-${i}`}
                    aria-hidden="true"
                    sx={gridGhostSx}
                  />
                ))}
              </>
            )}
            {/* sentinel: spans all columns so IntersectionObserver detects bottom */}
            <Box ref={sentinelRef} sx={{ gridColumn: "1 / -1", height: 1 }} />
          </Box>
        );

        return grid;
      }
      default:
        return null;
    }
  };

  if (allProjectsSuspended) {
    return <AccountSuspendedPage />;
  }

  return (
    <Box
      sx={{
        width: "100%",
        flex: 1,
        minHeight: 0,
        display: "flex",
        flexDirection: "column",
        overflow: "hidden",
        justifyContent: isCenteredLayout ? "center" : "flex-start",
      }}
    >
      <ProjectViewTabs />
      {/* Fixed header: title, subtitle, search bar */}
      {!hideHeaderBlock && (
        <Box
          sx={{
            flexShrink: 0,
            display: "flex",
            flexDirection: "column",
            alignItems: "center",
            textAlign: "center",
            pt: isCenteredLayout ? 1.5 : 2,
            pb: isCenteredLayout ? 1 : 1,
            px: 2,
          }}
        >
          <Box
            sx={{
              mb: isCenteredLayout ? 0.5 : 1,
              display: "flex",
              alignItems: "center",
              gap: 1.5,
            }}
          >
            <FolderOpen size={28} />
            <Typography
              variant="h4"
              component="div"
              sx={{ display: "flex", alignItems: "center" }}
            >
              {isLoading && !debouncedSearchQuery ? (
                <>
                  Your Projects&nbsp;(
                  <Skeleton
                    variant="text"
                    width={28}
                    sx={{ display: "inline-block" }}
                  />
                  )
                </>
              ) : (
                headerTitle
              )}
            </Typography>
          </Box>

          <Typography
            variant="subtitle2"
            color="text.secondary"
            sx={{ maxWidth: 600 }}
          >
            {headerSubtitle}
          </Typography>

          {showSearchBar && (
            <Box sx={{ mt: 2, width: "100%", maxWidth: 500 }}>
              {isLoading && !debouncedSearchQuery ? (
                <Skeleton variant="rounded" height={40} width="100%" />
              ) : (
                <TextField
                  fullWidth
                  placeholder={PROJECT_HUB_SEARCH_PLACEHOLDER}
                  value={searchQuery}
                  onChange={(e) => setSearchQuery(e.target.value)}
                  InputProps={{
                    startAdornment: (
                      <Search size={20} style={{ marginRight: 8 }} />
                    ),
                    endAdornment: searchQuery ? (
                      <InputAdornment position="end">
                        <IconButton
                          size="small"
                          aria-label="Clear search"
                          edge="end"
                          onClick={() => setSearchQuery("")}
                        >
                          <X size={16} />
                        </IconButton>
                      </InputAdornment>
                    ) : undefined,
                  }}
                  inputProps={{ autoComplete: "off" }}
                  sx={{
                    "& input:-webkit-autofill, & input:-webkit-autofill:hover, & input:-webkit-autofill:focus":
                      {
                        WebkitBoxShadow: "0 0 0 100px transparent inset",
                        WebkitTextFillColor: "inherit",
                        transition: "background-color 5000s ease-in-out 0s",
                      },
                  }}
                  size="small"
                />
              )}
            </Box>
          )}
        </Box>
      )}

      {/* Scrollable project grid — fills remaining height, triggers pagination on scroll */}
      <Box
        ref={scrollContainerRef}
        sx={{
          flex: isCenteredLayout ? "none" : "1 1 auto",
          minHeight: isCenteredLayout ? 0 : "auto",
          overflowY: "auto",
          overflowX: "hidden",
          px: 2,
          pb: isCenteredLayout ? 0 : 2,
        }}
      >
        {renderMainContent()}
      </Box>

      {showBackToTop &&
        createPortal(
          <IconButton
            aria-label="Back to top"
            onClick={() => {
              let el: HTMLElement | null = scrollContainerRef.current;
              while (el && el !== document.documentElement) {
                if (el.scrollTop > 0)
                  el.scrollTo({ top: 0, behavior: "smooth" });
                el = el.parentElement;
              }
            }}
            sx={{
              position: "fixed",
              bottom: 72,
              right: 24,
              bgcolor: "primary.main",
              color: "primary.contrastText",
              boxShadow: 4,
              zIndex: 1400,
              width: 44,
              height: 44,
              "&:hover": { bgcolor: "primary.dark" },
            }}
          >
            <ChevronUp size={22} />
          </IconButton>,
          document.body,
        )}
    </Box>
  );
}
