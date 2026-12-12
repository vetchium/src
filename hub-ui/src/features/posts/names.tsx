import { createContext, type ReactNode, useContext } from "react";
import type { Post } from "typespec/hub/posts/posts";
import type { ProfileCard } from "typespec/hub/profile/cards";
import { isHubHandle } from "typespec/hub/types";
import { useProfileCards } from "./queries";

const NamesContext = createContext<ReadonlyMap<string, ProfileCard>>(new Map());

/** The users a list of cards names beyond their owners (PST-UI-020, PST-UI-023). */
function namedHandles(posts: readonly Post[]): string[] {
  return (
    posts
      .flatMap((post) => {
        const target =
          post.embed?.state === "post"
            ? post.embed.post.quote_target
            : undefined;
        return [
          ...(post.repeated_by ? [post.repeated_by.handle] : []),
          ...(target?.type === "timeline_post" ? [target.owner] : []),
        ];
      })
      // A quote target's owner can be an alias, which read-cards refuses.
      .filter(isHubHandle)
  );
}

/**
 * One display-name lookup for a whole loaded list, so each card does not read
 * cards of its own (PST-THR-006).
 */
export function PostNames({
  posts,
  children,
}: {
  posts: readonly Post[];
  children: ReactNode;
}) {
  const cards = useProfileCards(namedHandles(posts));
  return (
    <NamesContext.Provider value={cards.data ?? emptyCards}>
      {children}
    </NamesContext.Provider>
  );
}

const emptyCards: ReadonlyMap<string, ProfileCard> = new Map();

/** A name from the cards, or `@handle` until the card arrives (PST-THR-006). */
export function nameOf(
  cards: ReadonlyMap<string, ProfileCard>,
  handle: string,
): string {
  return cards.get(handle)?.display_name ?? `@${handle}`;
}

export function useDisplayName(handle: string): string {
  return nameOf(useContext(NamesContext), handle);
}
