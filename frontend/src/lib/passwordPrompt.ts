/**
 * @file Queue of password requests for the one mounted PasswordDialog. Each
 * request is shown in turn, in the order it was made, and stays in the dialog
 * until its requester is done with it. The typed password is handed to the
 * requester only; nothing here keeps it.
 */

/**
 * One request the dialog shows: the file it is for, an error to show under
 * the field, whether a submitted password is being tried, and how many
 * passwords were submitted so far.
 */
export interface PasswordRequest {
  id: number;
  fileName: string;
  error?: string;
  busy: boolean;
  tries: number;
}

interface PendingRequest extends PasswordRequest {
  answer: (password: string | null) => void;
}

/**
 * Tries a submitted password. Resolves an error text to ask again with it
 * under the field, or undefined when the request is done.
 */
export type PasswordAttempt = (password: string) => Promise<string | undefined>;

let queue: PendingRequest[] = [];
let current: PasswordRequest | null = null;
const listeners = new Set<() => void>();
let nextId = 1;

function notify(): void {
  const head = queue[0];
  current = head ? { id: head.id, fileName: head.fileName, error: head.error, busy: head.busy, tries: head.tries } : null;
  for (const listener of listeners) listener();
}

function remove(id: number): void {
  queue = queue.filter((r) => r.id !== id);
  notify();
}

/**
 * Asks for the password of fileName. Each submitted value is passed to
 * attempt while the dialog stays on this request; an error text from attempt
 * asks again with it under the field. Resolves with the last submitted value,
 * or null when the user cancels. A rejected attempt ends the request and
 * rejects. Without attempt, the first submitted value ends the request.
 */
export function requestPassword(fileName: string, attempt?: PasswordAttempt): Promise<string | null> {
  return new Promise((resolve, reject) => {
    const request: PendingRequest = {
      id: nextId++,
      fileName,
      busy: false,
      tries: 0,
      answer: (password) => {
        if (password === null || !attempt) {
          remove(request.id);
          resolve(password);
          return;
        }
        request.busy = true;
        request.tries++;
        notify();
        attempt(password).then(
          (error) => {
            if (error === undefined) {
              remove(request.id);
              resolve(password);
              return;
            }
            request.busy = false;
            request.error = error;
            notify();
          },
          (err: unknown) => {
            remove(request.id);
            reject(err instanceof Error ? err : new Error(String(err)));
          },
        );
      },
    };
    queue.push(request);
    notify();
  });
}

/** The request the dialog shows now, or null when none is waiting. */
export function currentPasswordRequest(): PasswordRequest | null {
  return current;
}

/**
 * Calls listener whenever the current request changes; returns the
 * unsubscribe. When the last listener leaves, no dialog can show the waiting
 * requests, so each one not being tried resolves null as a cancel.
 */
export function subscribePasswordRequests(listener: () => void): () => void {
  listeners.add(listener);
  return () => {
    listeners.delete(listener);
    if (listeners.size > 0) return;
    for (const request of queue.filter((r) => !r.busy)) request.answer(null);
  };
}

/**
 * Answers the current request with password, or null for a cancel. Ignored
 * while a submitted password is being tried.
 */
export function answerPasswordRequest(id: number, password: string | null): void {
  const head = queue[0];
  if (head?.id !== id || head.busy) return;
  head.answer(password);
}
