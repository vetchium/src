import {
  type QueryClient,
  useInfiniteQuery,
  useMutation,
  useQuery,
  useQueryClient,
} from "@tanstack/react-query";
import type { ArticleState } from "typespec/hub/articles/articles";
import { hubAPI } from "../../api/hub";
import { postsQueryKey } from "../posts/queries";

/**
 * After a write that changes what readers of an Article see. The Timeline, a
 * profile tab, and the Article page that are not on screen are dropped, so
 * none shows the old text while it reads again; what is on screen reloads.
 */
export function refreshArticleReaders(queryClient: QueryClient) {
  queryClient.removeQueries({ queryKey: postsQueryKey, type: "inactive" });
  return queryClient.invalidateQueries({ queryKey: postsQueryKey });
}

/** A published Article as a reader sees it (ART-RD-005). */
export function useArticleQuery(owner: string, slug: string, enabled: boolean) {
  return useQuery({
    queryKey: [...postsQueryKey, "article", owner, slug],
    queryFn: () => hubAPI.getArticle({ owner, slug }),
    retry: false,
    enabled,
  });
}

export function useUnpublishArticleMutation() {
  const queryClient = useQueryClient();
  return useMutation({
    mutationFn: (articleID: string) =>
      hubAPI.unpublishArticle({ article_id: articleID }),
    onSuccess: () => refreshArticleReaders(queryClient),
  });
}

export function useDeleteArticleMutation() {
  const queryClient = useQueryClient();
  return useMutation({
    mutationFn: (articleID: string) =>
      hubAPI.deleteArticle({ article_id: articleID }),
    onSuccess: () => refreshArticleReaders(queryClient),
  });
}

export const myArticlesQueryKey = ["hub", "my-articles"] as const;

// The list changes with each save in the editor, so it is read again each time
// it is shown.
export function useArticleCountsQuery() {
  return useQuery({
    queryKey: [...myArticlesQueryKey, "counts"],
    queryFn: () => hubAPI.countMyArticles(),
    gcTime: 0,
  });
}

export function useMyArticlesQuery(state: ArticleState) {
  return useInfiniteQuery({
    queryKey: [...myArticlesQueryKey, "list", state],
    queryFn: ({ pageParam }) =>
      hubAPI.listMyArticles({ state, pagination_key: pageParam }),
    initialPageParam: undefined as string | undefined,
    getNextPageParam: (page) => page.next_pagination_key,
    gcTime: 0,
  });
}

/** The working copy as the editor opens it. The editor then owns it, so
 * nothing reads it again behind the author. */
export function useMyArticleQuery(articleID: string) {
  return useQuery({
    queryKey: ["hub", "my-article", articleID],
    queryFn: () => hubAPI.getMyArticle({ article_id: articleID }),
    retry: false,
    gcTime: 0,
    staleTime: Number.POSITIVE_INFINITY,
    refetchOnReconnect: false,
    refetchOnWindowFocus: false,
  });
}

export function articleVersionsQuery(articleID: string, latestVersion: number) {
  return {
    queryKey: ["hub", "my-article", articleID, "versions", latestVersion],
    queryFn: () => hubAPI.listArticleVersions({ article_id: articleID }),
    gcTime: 0,
  };
}

// A version never changes.
export function articleVersionQuery(articleID: string, version: number) {
  return {
    queryKey: ["hub", "my-article", articleID, "version", version],
    queryFn: () => hubAPI.getArticleVersion({ article_id: articleID, version }),
    staleTime: Number.POSITIVE_INFINITY,
  };
}
