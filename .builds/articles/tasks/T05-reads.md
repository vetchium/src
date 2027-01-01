# T05 Hub API: Read Articles and show them as posts across regions

## Requirements

ART-GEN-004, ART-PUB-005, ART-PUB-009, ART-IMG-005, ART-IMG-007, ART-RD-001,
ART-RD-002, ART-RD-005, ART-RD-006, ART-QTE-001, PST-RD-001 to PST-RD-004.

## Guides

`go.md`, `backend.md`, `federation.md`, `country-shards.md`, `articles.md`,
`posts.md`.

## Exemplars

- `backend/internal/postread/postread.go` (`post`, `Get`, `Posts`, `List`).
- `backend/handlers/mesh/posts.go` (`RelayListPosts`, `PeerListPosts`,
  `relayViewer`, `peerViewer`), `backend/internal/postsclient/client.go`
  (`PeerList`, `validList`), `backend/internal/routes/mesh_routes.go`.
- `backend/handlers/hub/posts/posts.go` `getOne`, `Get`, `List`.

## Steps

1. `postread.Reader` fills `Post.Article` for kind `article` in `Get`, `Posts`,
   and `List`, with one card query and one image query for a whole page, never
   one for each post. Every path that builds a `Post` must do it: Timeline,
   embeds, quote lists, quote targets, and Repeats. An Article post whose card is
   missing is left out.
2. `postread.Reader` needs an image signer. Give it to hub-api and mesh-api
   through the existing object-storage client.
3. `Article(ctx, did, slug)` in `postread` for `articles/get`.
4. `articles/get` in `backend/handlers/hub/articles/get.go`: resolve the owner,
   read locally or through the relay, then set `blocked_by_owner` and
   `viewer_repeated` with the helpers that `posts/get` uses.
5. Mesh relay and peer handlers in `backend/handlers/mesh/articles.go`, their
   routes, and `GetArticle` and `PeerGetArticle` in `postsclient` with a limit of
   4 MiB and a validator.
6. `posts/list` with `kind`: pass it to the local read and the mesh request, and
   bind it into the signed key.
7. Check the validators in `postsclient`: a `Post` of kind `article` has an
   `article` and no `body`; any other kind has a `body` and no `article`.

## Tests

Extend `posts_integration_test.go` in `handlers/mesh`, `postread` tests, and
`timeline_test.go`: an Article in a Timeline, as an embed, in a quote list, and
as a Repeat original, each from another tenant; an `unpublished` one in none; a
key of one `kind` refused for the other; a text of 200,000 four-byte code points
over the mesh.

## Checks

`make test-go`, `make test-go-static`, `make test-go-lint`, `make fmt`.

## Acceptance

- No list read selects `hub_article_versions.body`.

## Carried over
From T01: `ListPostsRequest.Kind` and `MeshListPostsRequest.Kind` are validated
(`article` only), but `posts/list` and `/api/mesh/posts/list` still ignore them.
From T02: for ART-RD-006 use the query `ListHubArticlePostsByAuthor` (there is
no kind filter on `ListHubPostsByAuthor`). `GetHubPostsByIDs` and
`GetHubLivePostsByIDs` already return Article posts, with a NULL body; cards
come from `GetHubArticleCards`. `articles/get` uses
`GetHubPublishedArticleBySlug`, then `GetHubPostsByIDs`.
From T03: `hubruntime.Server.ArticleImages` is set in `cmd/hub-api` only.
`cmd/mesh-api` must set it (its `objectstorage` client is `pictures`) before it
signs Article image URLs.
From T04: `backend/internal/articles` has `ImageSigner` and `Images` (one
text, one query). The card read needs one image query for a page, so it cannot
call `Images` for each card.
From T04: `SetHubArticlePostLive` copies the newest version's tags to the post
and counts a version made while unpublished as an edit.
