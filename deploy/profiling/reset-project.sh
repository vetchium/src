#!/bin/sh
# Runs on a host through `ssh … sh -s <project>`: removes every container,
# volume, and network of one Compose project by its labels, so a previous run
# goes away even when its files sat in another directory.
set -eu
filter="label=com.docker.compose.project=$1"
containers=$(docker ps --all --quiet --filter "$filter")
if [ -n "$containers" ]; then docker rm --force $containers >/dev/null; fi
volumes=$(docker volume ls --quiet --filter "$filter")
if [ -n "$volumes" ]; then docker volume rm $volumes >/dev/null; fi
networks=$(docker network ls --quiet --filter "$filter")
if [ -n "$networks" ]; then docker network rm $networks >/dev/null; fi
