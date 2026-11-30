import { useState, useSyncExternalStore, type FormEvent } from 'react';
import * as Dialog from '@radix-ui/react-dialog';
import {
  answerPasswordRequest,
  currentPasswordRequest,
  subscribePasswordRequests,
  type PasswordRequest,
} from '../lib/passwordPrompt';

/**
 * The password dialog for encrypted PDFs, mounted once in App. It shows the
 * request at the head of the passwordPrompt queue: Open (or Enter) answers it
 * with the typed value, Cancel (or Escape) with null. The dialog stays on the
 * request, with the form disabled, while a submitted value is tried. The value
 * lives only in the form's local state until it is submitted.
 */
export function PasswordDialog() {
  const request = useSyncExternalStore(subscribePasswordRequests, currentPasswordRequest);

  return (
    <Dialog.Root
      open={request !== null}
      onOpenChange={(open) => {
        if (!open && request) answerPasswordRequest(request.id, null);
      }}
    >
      <Dialog.Portal>
        <Dialog.Overlay className="fixed inset-0 bg-black/40" />
        <Dialog.Content
          data-testid="password-dialog"
          className="fixed left-1/2 top-1/2 -translate-x-1/2 -translate-y-1/2 bg-surface border border-border rounded-md shadow-lg w-96 px-6 pt-6 pb-4 flex flex-col gap-3 text-text"
        >
          {request && <PasswordForm key={`${request.id}:${request.tries}:${request.busy}`} request={request} />}
        </Dialog.Content>
      </Dialog.Portal>
    </Dialog.Root>
  );
}

// One request's form. It is keyed by the request, its submit count and its
// busy state, so it starts empty, and focused once enabled, for every try.
function PasswordForm({ request }: { request: PasswordRequest }) {
  const [value, setValue] = useState('');

  const submit = (event: FormEvent) => {
    event.preventDefault();
    answerPasswordRequest(request.id, value);
  };

  return (
    <form onSubmit={submit} className="flex flex-col gap-3">
      <Dialog.Title className="text-base font-semibold break-all">Password for {request.fileName}</Dialog.Title>
      <Dialog.Description className="text-sm text-text-secondary">
        This PDF is encrypted. Enter its user or owner password.
      </Dialog.Description>
      <input
        type="password"
        autoComplete="off"
        autoFocus
        disabled={request.busy}
        aria-label="Password"
        aria-invalid={request.error ? true : undefined}
        value={value}
        onChange={(e) => setValue(e.target.value)}
        className="text-sm px-2 py-1 rounded border border-border bg-surface text-text focus-visible:ring-2 focus-visible:ring-border-focus focus-visible:outline-none"
      />
      {request.error && !request.busy && (
        <p role="alert" className="text-sm text-error">
          {request.error}
        </p>
      )}
      <div className="flex justify-end gap-2 mt-1">
        <button
          type="button"
          disabled={request.busy}
          onClick={() => answerPasswordRequest(request.id, null)}
          className="text-sm px-3 py-1 rounded border border-border bg-surface hover:bg-surface-hover cursor-pointer focus-visible:ring-2 focus-visible:ring-border-focus focus-visible:outline-none"
        >
          Cancel
        </button>
        <button
          type="submit"
          disabled={request.busy}
          className="text-sm px-3 py-1 rounded border border-border bg-surface hover:bg-surface-hover cursor-pointer focus-visible:ring-2 focus-visible:ring-border-focus focus-visible:outline-none"
        >
          Open
        </button>
      </div>
    </form>
  );
}
