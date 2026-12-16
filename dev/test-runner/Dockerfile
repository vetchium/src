# The toolchain `make docker-test` runs `make test` with on a host that has
# only Docker and Make. Keep Go equal to backend/Dockerfile, Node equal to the
# portal Dockerfiles, and the Docker CLI equal to the dev-runner stage. The
# golang image brings gcc for `go test -race`, git, curl, and make.
FROM node:24.12.0-trixie-slim@sha256:35876cf614d84f076fcd51792d2ebe8ef21663d785d52ef09c2e459b0b199efa AS node

FROM docker:29.10.1-cli@sha256:960ff7847fdf81be967b26b92fb38d89a2c887452d9c4e235e82b39737183967 AS docker

FROM golang:1.27.5-trixie@sha256:0927a69e8e51ee2a7c8a9eebd81faf0dc9b363f3192a7e84f8c9b41635565f3c
RUN apt-get update && \
    apt-get install -y --no-install-recommends openssl && \
    rm -rf /var/lib/apt/lists/*
COPY --from=node /usr/local/bin/node /usr/local/bin/node
COPY --from=node /usr/local/lib/node_modules/npm/ /usr/local/lib/node_modules/npm/
RUN ln -s ../lib/node_modules/npm/bin/npm-cli.js /usr/local/bin/npm && \
    ln -s ../lib/node_modules/npm/bin/npx-cli.js /usr/local/bin/npx
COPY --from=docker /usr/local/bin/docker /usr/local/bin/docker
COPY --from=docker /usr/local/libexec/docker/cli-plugins/ /usr/local/libexec/docker/cli-plugins/
# The runner is root and the mounted repository belongs to the host user;
# without this, git refuses the repository and so does Go's VCS stamping.
RUN git config --system --add safe.directory '*'
