import { check, fail } from "k6";
import http from "k6/http";
import { baseURL } from "./accounts.ts";

export type Role = "hub" | "orgs";

export interface CallOptions {
  /** Statuses that are not failures; the default is 200. */
  expect?: number | readonly number[];
  /**
   * The region whose data the call is about, when it is not the caller's home
   * region. The request still goes to the caller's own API, which relays it
   * over the mesh, and its `cross_region` tag is `true`.
   */
  target?: string;
}

export interface Result<T> {
  status: number;
  /** The decoded JSON body, or undefined when the response had none. */
  body: T | undefined;
}

function idempotencyKey(): string {
  const random = () => Math.random().toString(36).slice(2, 10);
  return `k6-${random()}${random()}${random()}${random()}`;
}

// One session of one account against its home region's API. Every request
// carries the tags `name` (the operation path), `region` (the home region), and
// `cross_region`, so one dashboard panel can split any scenario by them.
export class Api {
  constructor(
    readonly role: Role,
    readonly region: string,
    private readonly token: string,
  ) {}

  post<T = undefined>(
    operation: string,
    body: unknown,
    options: CallOptions = {},
  ): Result<T> {
    return this.send<T>(
      operation,
      JSON.stringify(body),
      "application/json",
      options,
    );
  }

  /** A body that is not JSON, such as an offer letter PDF. */
  upload<T = undefined>(
    operation: string,
    payload: string,
    contentType: string,
    options: CallOptions = {},
  ): Result<T> {
    return this.send<T>(operation, payload, contentType, options);
  }

  private send<T>(
    operation: string,
    payload: string,
    contentType: string,
    options: CallOptions,
  ): Result<T> {
    const expected =
      options.expect === undefined
        ? [200]
        : typeof options.expect === "number"
          ? [options.expect]
          : [...options.expect];
    const name = `/api/${this.role}/${operation}`;
    const response = http.post(`${baseURL(this.region)}${name}`, payload, {
      headers: {
        // An empty token is a request without a session, such as a sign-in.
        ...(this.token !== "" && { Authorization: `Bearer ${this.token}` }),
        "Content-Type": contentType,
        "Idempotency-Key": idempotencyKey(),
      },
      tags: {
        name,
        region: this.region,
        cross_region: String((options.target ?? this.region) !== this.region),
      },
      responseCallback: http.expectedStatuses(
        { min: 200, max: 299 },
        ...expected,
      ),
    });
    const accepted = check(response, {
      [`${this.role} ${operation} answers ${expected.join(" or ")}`]: (r) =>
        expected.includes(r.status),
    });
    if (!accepted) {
      fail(`${name} answered ${response.status}: ${String(response.body)}`);
    }
    let body: T | undefined;
    if (response.body !== null && response.body !== "") {
      try {
        body = response.json() as T;
      } catch (_) {
        body = undefined;
      }
    }
    return { status: response.status, body };
  }
}

export function hub(region: string, token: string): Api {
  return new Api("hub", region, token);
}

export function orgs(region: string, token: string): Api {
  return new Api("orgs", region, token);
}
