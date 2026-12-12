import { expect, type Locator, type Page } from "@playwright/test";

/**
 * Follows a card's new-tab link to a post page (PST-UI-031). The click opens
 * the page in a new tab, as for a person; the test checks that tab's address,
 * closes it, and continues in the working tab, which holds the sign-in
 * (a session without "Remember me" lives in the tab that signed in).
 */
export async function openPostFromCard(
  page: Page,
  link: Locator,
): Promise<void> {
  const href = await link.getAttribute("href");
  if (href === null) throw new Error("the new-tab link has no href");
  const popup = page.context().waitForEvent("page");
  await link.click();
  const opened = await popup;
  await expect(opened).toHaveURL(new URL(href, page.url()).toString());
  await opened.close();
  await page.goto(new URL(href, page.url()).toString());
}

/** The new-tab link of the card that holds `scope`: one per post card. */
export function newTabLink(scope: Page | Locator): Locator {
  return scope.getByRole("link", { name: "Open the post in a new tab" });
}
