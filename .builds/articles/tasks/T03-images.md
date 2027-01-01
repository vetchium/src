# T03 Hub API: Upload Article images and delete the unused ones

## Requirements

ART-GEN-002, ART-LIM-001, ART-IMG-003, ART-IMG-004, ART-IMG-006, ART-IMG-007.

## Guides

`go.md`, `backend.md`, `object-storage.md`, `database.md`, `articles.md`.

## Exemplars

- `backend/handlers/hub/profile/picture_upload.go` (the whole flow).
- `backend/internal/objectstorage/client.go` (`PutLogo`, `DeleteLogo`,
  `SignLogoGet`, `EnsureBucket`).
- `backend/internal/workers/delete_org_logos.go` and where `cmd/workers`
  enables it.

## Steps

1. Bucket `hub-article-images`: `objectstorage` constants, `EnsureBucket`,
   `PutArticleImage`, `DeleteArticleImage`, `SignArticleImageGet` with a one-hour
   URL. Add it to the identity actions and checks in
   `dev/generate-seaweed-s3-secrets.sh`, `dev/seaweedfs-entrypoint.sh`, and
   `deploy/production/Makefile`; to the media router rule in `traefik/*.json`,
   `deploy/production/*/traefik.json`, `deploy/staging/*/traefik.json`, and
   `deploy/profiling/traefik.json`; to
   `backend/internal/appconfig/object_storage_topology_test.go`; and to
   `deploy/production/README.md` where it lists buckets. Search for
   `org-offer-letters` to find each place.
2. `backend/handlers/hub/articles/upload_image.go` `UploadImage`: the picture
   flow with the limits of ART-IMG-006, the unused-image limit in the staging
   statement, and the response `ArticleImage`. Extract what both uploads share
   only when it stays simple. Register `POST /api/hub/articles/upload-image`.
3. `backend/internal/workers/delete_hub_article_images.go`: job
   `delete-hub-article-images` on `PruneEphemeralDataTimer`.

## Tests

Go: limits, APNG, a disguised type, replay of a key, conflict of a key, the
fiftieth and fifty-first unused image, object-store failure and retry, and the
one-hour boundary of the job.

## Checks

`make test-go`, `make test-go-static`, `make test-go-lint`,
`make repository-json-check`, `make fmt`.

## Acceptance

- A used image survives the job. An image unused for more than one hour loses
  its row state and its bytes.

## Carried over
