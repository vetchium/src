#!/bin/sh
set -eu

language="${VETCHIUM_DEFAULT_LANGUAGE:-en-US}"
case "$language" in
  en-US|ta|de-DE) ;;
  *)
    echo "VETCHIUM_DEFAULT_LANGUAGE must be an Admin portal locale: en-US, ta, or de-DE" >&2
    exit 1
    ;;
esac

# The region's media origin, which the CSP in nginx.conf admits for images
# (MOD-CAS-007). It goes into an nginx directive, so only a bare origin passes.
media_origin="${VETCHIUM_MEDIA_ORIGIN:-}"
case "$media_origin" in
  "") ;;
  *[!A-Za-z0-9.:/-]* | http://*/* | https://*/*)
    echo "VETCHIUM_MEDIA_ORIGIN must be a bare HTTP(S) origin" >&2
    exit 1
    ;;
  http://?* | https://?*) ;;
  *)
    echo "VETCHIUM_MEDIA_ORIGIN must be a bare HTTP(S) origin" >&2
    exit 1
    ;;
esac
printf 'set $vetchium_media_origin "%s";\n' "$media_origin" \
  > /tmp/vetchium-media-origin.conf

printf 'globalThis.__VETCHIUM_CONFIG__ = Object.freeze({ defaultLanguage: "%s" });\n' \
  "$language" > /tmp/vetchium-runtime-config.js
