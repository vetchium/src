import {
  type AdminPermission,
  DeleteContent,
  ModerateContent,
  SuspendAccounts,
} from "typespec/admin/authorization/types";
import {
  type Action,
  type GetModerationCaseResponse,
  moderationActions,
} from "typespec/admin/moderation/moderation";

export const actionPermissions: Readonly<Record<Action, AdminPermission>> = {
  dismiss_reports: ModerateContent,
  hide: ModerateContent,
  restore: ModerateContent,
  delete: DeleteContent,
  suspend: SuspendAccounts,
  reinstate: SuspendAccounts,
};

export interface OfferedAction {
  action: Action;
  /** The permission that is missing, when the action shows disabled. */
  missing?: AdminPermission;
}

type ActionCase = Pick<
  GetModerationCaseResponse,
  "target_type" | "status" | "open_reports" | "content" | "allowed_actions"
>;

/** What the state of a case allows, whoever asks. */
function stateAllows(value: ActionCase, action: Action): boolean {
  if (action === "dismiss_reports") return value.open_reports > 0;
  if (value.target_type === "hub_user" || value.target_type === "org") {
    return (
      (action === "suspend" && value.status === "visible") ||
      (action === "reinstate" && value.status === "suspended")
    );
  }
  // Nothing is left to hide, restore, or delete of content that is gone.
  if (value.content?.words_removed !== false) return false;
  return (
    (action === "hide" && value.status === "visible") ||
    ((action === "restore" || action === "delete") && value.status === "hidden")
  );
}

/** The actions of the side panel: those the API allows, and those the state
 * allows but a permission withholds (MOD-UI-005). */
export function offeredActions(
  value: ActionCase,
  permissions: readonly string[],
): OfferedAction[] {
  return moderationActions.flatMap((action): OfferedAction[] => {
    if (value.allowed_actions.includes(action)) return [{ action }];
    const permission = actionPermissions[action];
    return !permissions.includes(permission) && stateAllows(value, action)
      ? [{ action, missing: permission }]
      : [];
  });
}
