/**
 * Decides when the editor sends the working copy and what an answer means
 * (ART-UI-003, ART-UI-004). It holds the newest text, so nothing else has to.
 */

export interface WorkingCopy {
  title: string;
  body: string;
  tags: string[];
}

export type StoredCopy = WorkingCopy & { revision: number };

export const idleDelay = 3_000;
export const maxDelay = 30_000;

/** What a failed save means: another writer, an answer that never came and
 * may have been stored, or a refusal that stored nothing. */
export type FailureKind = "conflict" | "lost" | "refused";

export interface AutosavePorts<Status extends { revision: number }> {
  save(request: StoredCopy): Promise<Status>;
  read(): Promise<StoredCopy>;
  classify(error: unknown): FailureKind;
  /** Why the API would refuse this copy, such as a field over its limit. */
  invalid(copy: WorkingCopy): string | undefined;
  saved(status: Status): void;
  now(): number;
  schedule(run: () => void, delay: number): () => void;
}

export interface AutosaveSnapshot {
  status: "saved" | "saving" | "failed" | "conflict";
  savedAt: number;
  error?: unknown;
  invalid?: string;
}

// The API trims the title and keeps no order of the tags.
export function sameCopy(a: WorkingCopy, b: WorkingCopy): boolean {
  return (
    a.body === b.body &&
    a.title.trim() === b.title.trim() &&
    a.tags.length === b.tags.length &&
    [...a.tags].sort().join() === [...b.tags].sort().join()
  );
}

export class Autosaver<Status extends { revision: number }> {
  private stored: StoredCopy;
  private copy: WorkingCopy;
  private readonly ports: AutosavePorts<Status>;
  /** Sent copies whose answers never came; the API may hold any of them. */
  private lost: WorkingCopy[] = [];
  private inFlight?: Promise<void>;
  private firstEditAt?: number;
  private lastEditAt = 0;
  private cancel?: () => void;
  private failure?: { error?: unknown; invalid?: string };
  private conflicted = false;
  private paused = false;
  private savedAt: number;
  private snapshot: AutosaveSnapshot;
  private readonly listeners = new Set<() => void>();

  constructor(
    stored: StoredCopy,
    savedAt: number,
    ports: AutosavePorts<Status>,
  ) {
    this.stored = stored;
    this.copy = stored;
    this.savedAt = savedAt;
    this.ports = ports;
    this.snapshot = { status: "saved", savedAt };
  }

  get current(): WorkingCopy {
    return this.copy;
  }

  /** Something would be lost if the page closed now. */
  unsaved = (): boolean =>
    this.conflicted || this.inFlight !== undefined || this.dirty();

  edit(change: Partial<WorkingCopy>): void {
    this.copy = { ...this.copy, ...change };
    this.lastEditAt = this.ports.now();
    this.firstEditAt ??= this.lastEditAt;
    this.plan();
    this.emit();
  }

  retry(): Promise<void> {
    return this.send();
  }

  /** Sends what is pending and returns the revision that holds the current
   * copy, for Save version and Publish. Undefined when it cannot be saved. */
  async settle(): Promise<number | undefined> {
    for (;;) {
      if (this.inFlight !== undefined) {
        await this.inFlight;
        continue;
      }
      if (this.conflicted) return undefined;
      if (!this.dirty()) return this.stored.revision;
      await this.send();
      if (this.failure !== undefined) return undefined;
    }
  }

  /** Another write found a newer revision (ART-UI-004). */
  conflict(): void {
    this.conflicted = true;
    this.plan();
    this.emit();
  }

  /** Takes the stored text in place of the current one. */
  reset(stored: StoredCopy): void {
    this.stored = stored;
    this.copy = stored;
    this.lost = [];
    this.failure = undefined;
    this.conflicted = false;
    this.firstEditAt = undefined;
    this.savedAt = this.ports.now();
    this.plan();
    this.emit();
  }

  /** Stops the timer, such as while the page is gone or the Article is being
   * deleted. */
  pause(): void {
    this.paused = true;
    this.plan();
  }

  resume(): void {
    this.paused = false;
    this.plan();
  }

  subscribe = (listener: () => void): (() => void) => {
    this.listeners.add(listener);
    return () => this.listeners.delete(listener);
  };

  getSnapshot = (): AutosaveSnapshot => this.snapshot;

  private dirty(): boolean {
    return this.lost.length > 0 || !sameCopy(this.copy, this.stored);
  }

  private plan(): void {
    this.cancel?.();
    this.cancel = undefined;
    if (
      this.paused ||
      this.conflicted ||
      this.inFlight !== undefined ||
      this.firstEditAt === undefined ||
      !this.dirty()
    ) {
      return;
    }
    const due = Math.min(
      this.lastEditAt + idleDelay,
      this.firstEditAt + maxDelay,
    );
    this.cancel = this.ports.schedule(
      () => void this.send(),
      Math.max(0, due - this.ports.now()),
    );
  }

  private send(): Promise<void> {
    if (this.inFlight !== undefined) return this.inFlight;
    if (this.conflicted || !this.dirty()) return Promise.resolve();
    this.firstEditAt = undefined;
    const invalid = this.ports.invalid(this.copy);
    if (invalid !== undefined) {
      this.failure = { invalid };
      this.plan();
      this.emit();
      return Promise.resolve();
    }
    this.failure = undefined;
    const sent = { ...this.copy, title: this.copy.title.trim() };
    // `run` reaches its first await before it can settle, so the field is set
    // before `finally` clears it.
    this.inFlight = this.run(sent).finally(() => {
      this.inFlight = undefined;
      this.plan();
      this.emit();
    });
    this.plan();
    this.emit();
    return this.inFlight;
  }

  private async run(sent: WorkingCopy): Promise<void> {
    try {
      const status = await this.ports.save({
        ...sent,
        revision: this.stored.revision,
      });
      this.accept({ ...sent, revision: status.revision });
      this.ports.saved(status);
    } catch (error) {
      const kind = this.ports.classify(error);
      if (kind === "conflict") {
        await this.resolveConflict();
        return;
      }
      if (kind === "lost") this.lost.push(sent);
      this.failure = { error };
    }
  }

  private accept(stored: StoredCopy): void {
    this.stored = stored;
    this.lost = [];
    this.savedAt = this.ports.now();
  }

  // The conflict can be with this page's own write whose answer was lost.
  private async resolveConflict(): Promise<void> {
    if (this.lost.length === 0) {
      this.conflicted = true;
      return;
    }
    let read: StoredCopy;
    try {
      read = await this.ports.read();
    } catch (error) {
      this.failure = { error };
      return;
    }
    if (!this.lost.some((sent) => sameCopy(sent, read))) {
      this.conflicted = true;
      return;
    }
    this.accept(read);
    if (this.dirty()) this.firstEditAt ??= this.ports.now();
  }

  private emit(): void {
    const status = this.conflicted
      ? "conflict"
      : this.inFlight !== undefined
        ? "saving"
        : this.failure !== undefined
          ? "failed"
          : this.dirty()
            ? "saving"
            : "saved";
    const next: AutosaveSnapshot = {
      status,
      savedAt: this.savedAt,
      error: this.failure?.error,
      invalid: this.failure?.invalid,
    };
    const last = this.snapshot;
    if (
      next.status === last.status &&
      next.savedAt === last.savedAt &&
      next.error === last.error &&
      next.invalid === last.invalid
    ) {
      return;
    }
    this.snapshot = next;
    for (const listener of this.listeners) listener();
  }
}
