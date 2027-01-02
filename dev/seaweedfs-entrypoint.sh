#!/bin/sh
set -eu

config=/run/secrets/seaweed_s3_config
if ! test -s "$config" || ! grep -Eq '^\{"identities":\[\{"name":"vetchium-hub-media","credentials":\[\{"accessKey":"[A-Za-z0-9]{16,}","secretKey":"[A-Za-z0-9]{32,}"\}\],"actions":\["Admin:hub-profile-pictures","Read:hub-profile-pictures","List:hub-profile-pictures","Write:hub-profile-pictures","Admin:org-logos","Read:org-logos","List:org-logos","Write:org-logos","Admin:org-offer-letters","Read:org-offer-letters","List:org-offer-letters","Write:org-offer-letters","Admin:hub-article-images","Read:hub-article-images","List:hub-article-images","Write:hub-article-images"\]\}\]\}$' "$config"; then
    echo 'SeaweedFS S3 credentials are missing or unsafe' >&2
    exit 1
fi

# One process runs the master, volume server, filer, and S3 gateway. The
# command line binds every role but S3 to loopback.
exec /usr/bin/weed server -s3 -s3.config="$config" "$@"
