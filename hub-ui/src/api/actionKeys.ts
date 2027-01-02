import type { IdempotencyKey } from "typespec/common/idempotency";

/**
 * One Idempotency-Key for each action: a retry after a lost answer sends the
 * same one, and a success or a definite refusal ends it.
 */
export function createActionKeys(isDefinite: (error: unknown) => boolean) {
  const keys = new Map<string, IdempotencyKey>();
  return async <Result>(
    action: string,
    send: (key: IdempotencyKey) => Promise<Result>,
  ): Promise<Result> => {
    const key = keys.get(action) ?? crypto.randomUUID();
    keys.set(action, key);
    try {
      const result = await send(key);
      keys.delete(action);
      return result;
    } catch (error) {
      if (isDefinite(error)) keys.delete(action);
      throw error;
    }
  };
}
