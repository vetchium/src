import type { Scenario } from "k6/options";
import {
  acceptInvitation,
  applyToHotOpening,
  chatWithAgency,
  createBesideApplications,
  findAccounts,
  postToFollowers,
  prepare,
  searchTenants,
  signInWithSecondFactor,
} from "../lib/contention.ts";
import { durationEnv } from "../lib/env.ts";
import { thresholds } from "../lib/options.ts";

const duration = durationEnv("HOLD", "5m");

// A fixed rate a minute, whatever the sizing: the point is that the pairs that
// could wait for each other run at the same time.
function perMinute(run: string, rate: number): Scenario {
  return {
    executor: "constant-arrival-rate",
    exec: run,
    rate,
    timeUnit: "1m",
    duration,
    preAllocatedVUs: 10,
    maxVUs: 100,
  };
}

export const options = {
  setupTimeout: "10m",
  scenarios: {
    apply: perMinute("apply", 120),
    createOpening: perMinute("createOpening", 6),
    chat: perMinute("chat", 120),
    signIn: perMinute("signIn", 30),
    post: perMinute("post", 6),
    accept: perMinute("accept", 12),
    lookup: perMinute("lookup", 12),
    searchCached: perMinute("searchCached", 60),
    searchUncached: perMinute("searchUncached", 60),
  },
  // A threshold on a tag makes the summary show that scenario by itself.
  thresholds: {
    ...thresholds,
    "http_req_duration{scenario:apply}": ["p(99)<1000"],
    "http_req_duration{scenario:chat}": ["p(99)<1000"],
    "http_req_duration{scenario:signIn}": ["p(99)<1000"],
    "http_req_duration{scenario:post}": ["p(99)<1000"],
    "http_req_duration{scenario:lookup}": ["p(99)<1000"],
    "http_req_duration{scenario:searchCached}": ["p(99)<1000"],
    "http_req_duration{scenario:searchUncached}": ["p(99)<1000"],
  },
  summaryTrendStats: ["avg", "min", "med", "max", "p(95)", "p(99)"],
};

export const setup = prepare;

type Data = ReturnType<typeof prepare>;

export const apply = (data: Data) => applyToHotOpening(data);
export const createOpening = (data: Data) => createBesideApplications(data);
export const chat = (data: Data) => chatWithAgency(data);
export const signIn = (data: Data) => signInWithSecondFactor(data);
export const post = (data: Data) => postToFollowers(data);
export const accept = (data: Data) => acceptInvitation(data);
export const lookup = (data: Data) => findAccounts(data);
export const searchCached = (data: Data) => searchTenants(data, true);
export const searchUncached = (data: Data) => searchTenants(data, false);
