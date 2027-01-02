// The addresses of an Article's screens (ART-SLG-004, ART-SLG-005).

export function articlePath(
  address: string,
  slug: string,
  replyID?: string,
  tab?: "quotes",
): string {
  const reply = replyID === undefined ? "" : `/replies/${replyID}`;
  const query = tab === undefined ? "" : `?tab=${tab}`;
  return `/u/${address}/articles/${encodeURIComponent(slug)}${reply}${query}`;
}

export function articleEditPath(articleID: string): string {
  return `/articles/${articleID}/edit`;
}
