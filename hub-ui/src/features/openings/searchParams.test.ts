import assert from "node:assert/strict";
import test from "node:test";
import { filtersFromParams, paramsFromFilters } from "./searchParams.ts";

test("every filter round-trips through the URL in the listed order", () => {
  const query =
    "q=engineer&org=example.com&tag=golang&tag=python" +
    "&country=SG&country=IN&arrangement=remote&employment=full_time" +
    "&posted=7&experience=4&education=master&salary=1&sort=match";
  const filters = filtersFromParams(new URLSearchParams(query), true);
  assert.deepEqual(filters, {
    keyword: "engineer",
    org_domain: "example.com",
    tag_oids: ["golang", "python"],
    work_countries: ["SG", "IN"],
    work_arrangements: ["remote"],
    employment_types: ["full_time"],
    posted_within_days: 7,
    experience_years: 4,
    education_level: "master",
    salary_disclosed: true,
    sort: "ideal_job_match",
  });
  assert.equal(paramsFromFilters(filters).toString(), query);
});

test("sort=match needs a saved ideal job, and any other sort is dropped", () => {
  const read = (query: string, idealJobSaved: boolean) =>
    filtersFromParams(new URLSearchParams(query), idealJobSaved);
  assert.deepEqual(read("q=go&sort=match", false), { keyword: "go" });
  for (const query of [
    "sort=newest",
    "sort=ideal_job_match",
    "sort=Match",
    "sort=match&sort=match",
  ])
    assert.deepEqual(read(query, true), {}, query);
  assert.equal(paramsFromFilters({ sort: "newest" }).toString(), "");
});

test("hand-edited values the API would refuse are dropped", () => {
  const filters = filtersFromParams(
    new URLSearchParams(
      "q=a&region=usa1&org=not a domain&tag=golang&tag=Bad_Tag&tag=golang" +
        "&country=sg&country=XX&arrangement=office&employment=full_time" +
        "&posted=3&experience=4.5&education=phd&salary=yes",
    ),
    true,
  );
  assert.deepEqual(filters, {
    tag_oids: ["golang"],
    work_countries: ["SG"],
    employment_types: ["full_time"],
  });
});

test("a list over its limit is dropped whole", () => {
  const tags = ["a1", "a2", "a3", "a4", "a5", "a6"]
    .map((tag) => `tag=${tag}`)
    .join("&");
  assert.deepEqual(filtersFromParams(new URLSearchParams(tags), true), {});
});
