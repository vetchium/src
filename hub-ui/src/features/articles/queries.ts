import {
  type QueryClient,
  useMutation,
  useQuery,
  useQueryClient,
} from "@tanstack/react-query";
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
