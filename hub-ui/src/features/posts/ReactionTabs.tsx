import { Tabs } from "antd";
import { useTranslation } from "react-i18next";
import { useSearchParams } from "react-router";
import type { Post } from "typespec/hub/posts/posts";
import type { Reply } from "typespec/hub/posts/replies";
import { QuotesList } from "./QuotesList";
import { Thread } from "./Thread";

/** The open tab, which the URL keeps. */
export function useReactionTab(): "replies" | "quotes" {
  const [search] = useSearchParams();
  return search.get("tab") === "quotes" ? "quotes" : "replies";
}

/** The replies and quotes of a post, on its page and on an Article's. */
export function ReactionTabs({
  post,
  viewer,
  focusID,
  posted,
}: {
  post: Post;
  viewer: string | undefined;
  focusID: string | undefined;
  /** Top-level replies posted from the composer (PST-UI-030). */
  posted: readonly Reply[];
}) {
  const { t } = useTranslation();
  const tab = useReactionTab();
  const [, setSearch] = useSearchParams();
  return (
    <Tabs
      activeKey={tab}
      onChange={(key) =>
        setSearch(key === "quotes" ? { tab: key } : {}, { replace: true })
      }
      items={[
        {
          key: "replies",
          label: t("posts.repliesTab", { count: post.reply_count }),
          children: (
            <Thread
              post={post}
              viewer={viewer}
              focusID={focusID}
              posted={posted.filter((reply) => reply.post_id === post.post_id)}
            />
          ),
        },
        {
          key: "quotes",
          label: t("posts.quotesTab", { count: post.quote_count }),
          children: <QuotesList target={post} />,
        },
      ]}
    />
  );
}
