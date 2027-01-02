export interface ItemEdges {
  top: number;
  bottom: number;
}

/**
 * The index of the item that j (`step` 1) or k (`step` -1) moves to, or
 * undefined at the end of the list. `items` are in page order, with edges
 * relative to the top of the window. `current` is the focused item, or -1.
 * Once it is scrolled out of view, or without one, the move starts from what
 * the window shows.
 */
export function itemToFocus(
  items: readonly ItemEdges[],
  current: number,
  step: 1 | -1,
  windowHeight: number,
): number | undefined {
  const from = items[current];
  let next: number;
  if (from !== undefined && from.bottom > 0 && from.top < windowHeight) {
    next = current + step;
  } else if (step === 1) {
    next = items.findIndex((item) => item.top >= 0);
  } else {
    next = items.filter((item) => item.top < 0).length - 1;
  }
  return items[next] === undefined ? undefined : next;
}
