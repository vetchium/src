import { useLocation, useNavigate } from "react-router";

/** The page of a paginated list, held in the URL as the key that reads it. The
 * keys of the pages before it travel with the history entry, so a reload and
 * the browser's Back keep the place. */
export function usePageKey() {
  const location = useLocation();
  const navigate = useNavigate();
  const params = new URLSearchParams(location.search);
  const key = params.get("after") ?? undefined;
  const state = location.state as { previous?: (string | undefined)[] } | null;
  const previous = state?.previous ?? [];

  const go = (next: string | undefined, keys: (string | undefined)[]) => {
    const query = new URLSearchParams(location.search);
    if (next === undefined) query.delete("after");
    else query.set("after", next);
    const search = query.toString();
    void navigate(
      { search: search === "" ? "" : `?${search}` },
      { state: { previous: keys } },
    );
  };
  return {
    key,
    next: (nextKey: string) => go(nextKey, [...previous, key]),
    // A page opened from a copied address has no keys before it.
    previous: () => go(previous.at(-1), previous.slice(0, -1)),
    first: () => go(undefined, []),
  };
}
