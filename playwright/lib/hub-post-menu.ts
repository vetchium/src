import { expect, type Locator, type Page } from "@playwright/test";

type Scope = Page | Locator;

/** Menus render in a popup outside the scope, so items are found page-wide. */
function pageOf(scope: Scope): Page {
  return "page" in scope ? (scope.page() as Page) : scope;
}
export type MenuName = "Post actions" | "Reply actions";

/** Opens the owner's menu inside a scope and clicks one item of it. */
export async function chooseMenuItem(
  scope: Scope,
  menu: MenuName,
  item: string,
): Promise<void> {
  await scope.getByRole("button", { name: menu }).click();
  await pageOf(scope)
    .getByRole("menuitem", { name: item, exact: true })
    .click();
}

/**
 * Asserts that a menu holds, or does not hold, an item. A scope with no menu
 * holds no item.
 */
export async function expectMenuItem(
  scope: Scope,
  menu: MenuName,
  item: string,
  present: boolean,
): Promise<void> {
  const button = scope.getByRole("button", { name: menu });
  // count() does not wait, so only an expected absence may rest on it.
  if (!present && (await button.count()) === 0) return;
  await button.click();
  const entry = pageOf(scope).getByRole("menuitem", {
    name: item,
    exact: true,
  });
  if (present) await expect(entry).toBeVisible();
  else await expect(entry).toHaveCount(0);
  await pageOf(scope).keyboard.press("Escape");
}
