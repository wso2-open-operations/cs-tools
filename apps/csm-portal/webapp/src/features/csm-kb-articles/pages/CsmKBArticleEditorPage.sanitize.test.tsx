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

import { render, screen } from "@testing-library/react";
import { describe, expect, it, vi } from "vitest";
import "@testing-library/jest-dom/vitest";
import { MemoryRouter, Route, Routes } from "react-router";
import type { KBArticle } from "@features/csm-kb-articles/types/csmKbArticles";

let article: KBArticle | undefined;
const mutation = () => ({ mutate: vi.fn(), isPending: false, error: null });

vi.mock("@components/rich-text-editor/Editor", () => ({ default: () => null }));
vi.mock("@config/apiConfig", () => ({
  apiConfig: { backendUrl: "https://example.test" },
}));
vi.mock("@hooks/useNavTransition", () => ({ useNavTransition: () => vi.fn() }));
vi.mock("@context/current-user/CurrentUserContext", () => ({
  useCurrentUser: () => ({ user: { id: "user-1" } }),
}));
vi.mock("@features/csm-kb-articles/api/useGetKBArticle", () => ({
  useGetKBArticle: () => ({
    data: article,
    isLoading: false,
    isError: false,
    error: null,
  }),
}));
vi.mock("@features/csm-kb-articles/api/useGetKBArticleHistory", () => ({
  useGetKBArticleHistory: () => ({ data: { history: [] } }),
}));
vi.mock("@features/csm-kb-articles/api/useListKnowledgeBases", () => ({
  useListKnowledgeBases: () => ({ data: { knowledgeBases: [] }, isSuccess: true, isError: false }),
}));
vi.mock("@features/csm-kb-articles/api/useSearchTeams", () => ({
  useSearchTeams: () => ({ data: [] }),
}));
vi.mock("@features/csm-kb-articles/api/useCreateKBArticle", () => ({
  useCreateKBArticle: () => mutation(),
}));
vi.mock("@features/csm-kb-articles/api/usePatchKBArticleContent", () => ({
  usePatchKBArticleContent: () => mutation(),
}));
vi.mock("@features/csm-kb-articles/api/usePatchKBArticleState", () => ({
  usePatchKBArticleState: () => mutation(),
}));
vi.mock("@features/csm-kb-articles/api/useDeleteKBArticle", () => ({
  useDeleteKBArticle: () => mutation(),
}));
vi.mock("@features/csm-kb-articles/components/KBArticleHistoryPanel", () => ({
  default: () => null,
}));

import CsmKBArticleEditorPage from "@features/csm-kb-articles/pages/CsmKBArticleEditorPage";

const DRAFT: KBArticle = {
  id: "art-1",
  knowledgeBaseId: "kb-1",
  title: "How to rotate keys",
  body: "<p>Steps</p>",
  state: "draft",
  authorId: "user-1",
  reviewerId: null,
  sourceCaseId: null,
  rejectionComment: null,
  updatedBy: null,
  teamKey: null,
  createdOn: "2026-10-01T00:00:00Z",
  updatedOn: "2026-10-01T00:00:00Z",
  publishedOn: null,
  retiredOn: null,
};

function renderArticle() {
  return render(
    <MemoryRouter initialEntries={["/knowledge/my-articles/art-1"]}>
      <Routes>
        <Route path="/knowledge/my-articles/:id" element={<CsmKBArticleEditorPage />} />
      </Routes>
    </MemoryRouter>,
  );
}

describe("CsmKBArticleEditorPage: published view", () => {
  it("renders the stored body through the comment profile: formatting and links kept, the rest removed", () => {
    article = {
      ...DRAFT,
      state: "published",
      body:
        '<p>Run <strong>step one</strong> then see <a href="https://example.com/docs">the docs</a>.</p>' +
        '<style>p{display:none}</style><form action="https://example.com"><input name="q"></form>' +
        '<p style="color:red" onclick="alert(1)">step two</p>',
    };
    const { container } = renderArticle();

    expect(screen.getByRole("button", { name: "Edit this article" })).toBeInTheDocument();
    expect(container.querySelector("strong")?.textContent).toBe("step one");
    expect(container.querySelector('a[href="https://example.com/docs"]')).not.toBeNull();
    expect(container.querySelector("form, input, style")).toBeNull();
    const second = screen.getByText("step two");
    expect(second.getAttribute("style")).toBe("color: red");
    expect(second.getAttribute("onclick")).toBeNull();
  });
});
