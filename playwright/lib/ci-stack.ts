import { readFileSync } from "node:fs";
import { dirname, resolve } from "node:path";
import { fileURLToPath } from "node:url";

const composeFile = resolve(
  dirname(fileURLToPath(import.meta.url)),
  "../../docker-compose-ci.json",
);

const compose: unknown = JSON.parse(readFileSync(composeFile, "utf8"));

const projectName = (() => {
  if (
    typeof compose !== "object" ||
    compose === null ||
    !("name" in compose) ||
    typeof compose.name !== "string"
  ) {
    throw new Error(`${composeFile} must pin the Compose project name`);
  }
  return compose.name;
})();

/**
 * The CI stack container running one service. Tests reach containers with
 * `docker exec` on this name rather than `docker compose exec`, which loads
 * the whole Compose project and costs about ten times the CPU per call.
 */
export function ciContainer(service: string): string {
  return `${projectName}-${service}-1`;
}

/**
 * The loopback host port where the CI stack publishes one service's container
 * port, read from a `127.0.0.1:<host>:<container>` entry.
 */
export function ciLoopbackPort(service: string, containerPort: number): number {
  const services =
    typeof compose === "object" && compose !== null && "services" in compose
      ? (compose.services as Record<string, { ports?: unknown }>)
      : {};
  const ports = services[service]?.ports;
  if (Array.isArray(ports)) {
    for (const entry of ports) {
      const match =
        typeof entry === "string"
          ? /^127\.0\.0\.1:(\d+):(\d+)$/.exec(entry)
          : null;
      if (match && Number(match[2]) === containerPort) {
        return Number(match[1]);
      }
    }
  }
  throw new Error(
    `${composeFile} must publish ${service}:${containerPort} on 127.0.0.1`,
  );
}
