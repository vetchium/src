import { APIError } from "@vetchium/portal-ui/api";
import { useCallback, useRef } from "react";
import type { IdempotencyKey } from "typespec/common/idempotency";

/**
 * One Idempotency-Key for each action: a retry after a lost answer sends the
 * same one, and a success or a refusal ends it.
 */
export function useActionKey() {
  const keys = useRef(new Map<string, IdempotencyKey>());
  return useCallback(
    async <Result>(
      action: string,
      send: (key: IdempotencyKey) => Promise<Result>,
    ): Promise<Result> => {
      const key = keys.current.get(action) ?? crypto.randomUUID();
      keys.current.set(action, key);
      try {
        const result = await send(key);
        keys.current.delete(action);
        return result;
      } catch (error) {
        if (error instanceof APIError && error.status < 500) {
          keys.current.delete(action);
        }
        throw error;
      }
    },
    [],
  );
}
