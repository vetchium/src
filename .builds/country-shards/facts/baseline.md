# Baseline of `main` at 781bca26 (2026-12-26)

`make -k test`: every static check, Go suite, and portal check passed. Playwright:
1446 passed, 1 failed.

- `api/application-retention.spec.ts:577` "a local applicant is emailed about
  changes, never their content" failed in the full run and in 3 of 5 single
  runs: a status event could overtake the first one and lose the email. Fixed
  in the commit "Hub applications: Email a status change that overtakes the
  apply". It must pass now.
- `make[1]: [typespec-check-ready] Error 1 (ignored)` is the known `npm audit`
  finding of `docs/todo.md`.
- `docs/todo.md` "Flaky Playwright specs" lists specs that can fail under full
  load. Rerun such a spec alone with one worker; it must then pass.

The full run took about 10 minutes. The Playwright part takes about 6.
