import { APIError } from "@vetchium/portal-ui/api";
import { useState } from "react";
import { createActionKeys } from "./actionKeys";

/** The action keys of one component. A server error or a lost answer is not a
 * definite answer, so the next try replays. */
export function useActionKey() {
  const [withKey] = useState(() =>
    createActionKeys(
      (error) => error instanceof APIError && error.status < 500,
    ),
  );
  return withKey;
}
