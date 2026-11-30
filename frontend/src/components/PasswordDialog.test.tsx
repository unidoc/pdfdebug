/**
 * The password dialog behind every open of an encrypted PDF. openPDFFile tries
 * OpenFile first; when the backend answers "password required" it asks the
 * mounted PasswordDialog and retries with OpenFileWithPassword until the file
 * opens or the user cancels.
 *
 * Run: cd frontend && npx vitest run src/components/PasswordDialog.test.tsx
 */
import { render, screen, fireEvent, waitFor, within, act } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { describe, test, expect, vi, beforeEach } from 'vitest';
import { PasswordDialog } from './PasswordDialog';
import { openPDFFile, type OpenPDFResult } from '../hooks/usePDFService';

const b = vi.hoisted(() => ({
  OpenFile: vi.fn(),
  OpenFileWithPassword: vi.fn(),
  GetTreeRoot: vi.fn(),
  GetChildren: vi.fn(),
  CloseDocument: vi.fn(),
}));

vi.mock('../../bindings/unidoc-pdf-debugger/internal/pdfservice/pdfservice.js', () => ({
  OpenFile: (...a: unknown[]) => b.OpenFile(...a),
  OpenFileWithPassword: (...a: unknown[]) => b.OpenFileWithPassword(...a),
  GetTreeRoot: (...a: unknown[]) => b.GetTreeRoot(...a),
  GetChildren: (...a: unknown[]) => b.GetChildren(...a),
  CloseDocument: (...a: unknown[]) => b.CloseDocument(...a),
  OpenFileDialog: vi.fn(),
  RecordRecentFile: vi.fn().mockResolvedValue(undefined),
}));

const PATH = '/docs/locked.pdf';

function backendError(message: string) {
  return new Error(JSON.stringify({ message, cause: {}, kind: 'RuntimeError' }));
}

function docInfo(tabId: string) {
  return { tabId, fileName: 'locked.pdf', filePath: PATH, pageCount: 1, fileSize: 2048, error: '', authenticatedAs: 'user' };
}

async function dialog() {
  return screen.findByRole('dialog');
}

function field(d: HTMLElement): HTMLInputElement {
  const input = d.querySelector('input');
  if (!input) throw new Error('the dialog has no input');
  return input as HTMLInputElement;
}

function typeAndOpen(d: HTMLElement, value: string) {
  fireEvent.change(field(d), { target: { value } });
  fireEvent.click(within(d).getByRole('button', { name: 'Open' }));
}

/** Starts an open that needs a password and returns its pending result. */
function startLockedOpen(): Promise<OpenPDFResult | null> {
  b.OpenFile.mockRejectedValue(backendError('encrypted PDF: password required'));
  let p!: Promise<OpenPDFResult | null>;
  act(() => {
    p = openPDFFile(PATH);
  });
  return p;
}

beforeEach(() => {
  for (const fn of Object.values(b)) fn.mockReset();
  b.GetTreeRoot.mockResolvedValue({ id: 'root', label: 'Catalog' });
  b.GetChildren.mockResolvedValue([]);
  b.CloseDocument.mockResolvedValue(undefined);
});

describe('PasswordDialog', () => {
  test('a file the empty password opens shows no dialog', async () => {
    render(<PasswordDialog />);
    b.OpenFile.mockResolvedValue(docInfo('tab-open'));

    const result = await openPDFFile(PATH);

    expect(result?.tabId).toBe('tab-open');
    expect(screen.queryByRole('dialog')).not.toBeInTheDocument();
    expect(b.OpenFileWithPassword).not.toHaveBeenCalled();
  });

  test('the title names the file and the field is a password input with autocomplete off', async () => {
    render(<PasswordDialog />);
    void startLockedOpen();

    const d = await dialog();
    expect(d).toHaveTextContent('locked.pdf');
    const input = field(d);
    expect(input).toHaveAttribute('type', 'password');
    expect(input).toHaveAttribute('autocomplete', 'off');
    expect(within(d).getByRole('button', { name: 'Open' })).toBeInTheDocument();
    expect(within(d).getByRole('button', { name: 'Cancel' })).toBeInTheDocument();
  });

  test('Open calls OpenFileWithPassword once with the typed value and resolves the opened document', async () => {
    render(<PasswordDialog />);
    b.OpenFileWithPassword.mockResolvedValue(docInfo('tab-pw'));
    const pending = startLockedOpen();

    typeAndOpen(await dialog(), 'userpw');

    const result = await pending;
    expect(b.OpenFileWithPassword).toHaveBeenCalledTimes(1);
    expect(b.OpenFileWithPassword).toHaveBeenCalledWith(PATH, 'userpw');
    expect(result?.tabId).toBe('tab-pw');
    expect(b.GetTreeRoot).toHaveBeenCalledWith('tab-pw');
    expect(b.GetChildren).toHaveBeenCalledWith('tab-pw', 'root');
    await waitFor(() => expect(screen.queryByRole('dialog')).not.toBeInTheDocument());
  });

  test('Enter in the field submits', async () => {
    render(<PasswordDialog />);
    b.OpenFileWithPassword.mockResolvedValue(docInfo('tab-enter'));
    const pending = startLockedOpen();

    await userEvent.type(field(await dialog()), 'userpw{Enter}');

    expect((await pending)?.tabId).toBe('tab-enter');
    expect(b.OpenFileWithPassword).toHaveBeenCalledTimes(1);
  });

  test('a wrong password keeps the dialog open, clears and focuses the field and shows Wrong password', async () => {
    render(<PasswordDialog />);
    b.OpenFileWithPassword
      .mockRejectedValueOnce(backendError('encrypted PDF: wrong password'))
      .mockResolvedValueOnce(docInfo('tab-second'));
    const pending = startLockedOpen();

    typeAndOpen(await dialog(), 'nope');

    await waitFor(() => expect(screen.getByRole('dialog')).toHaveTextContent('Wrong password'));
    const d = screen.getByRole('dialog');
    expect(field(d).value).toBe('');
    expect(field(d)).toHaveFocus();

    typeAndOpen(d, 'userpw');
    expect((await pending)?.tabId).toBe('tab-second');
    expect(b.OpenFileWithPassword.mock.calls).toEqual([
      [PATH, 'nope'],
      [PATH, 'userpw'],
    ]);
  });

  test('Cancel resolves null and closes the dialog', async () => {
    render(<PasswordDialog />);
    const pending = startLockedOpen();

    fireEvent.click(within(await dialog()).getByRole('button', { name: 'Cancel' }));

    expect(await pending).toBeNull();
    await waitFor(() => expect(screen.queryByRole('dialog')).not.toBeInTheDocument());
    expect(b.OpenFileWithPassword).not.toHaveBeenCalled();
  });

  test('Escape resolves null', async () => {
    render(<PasswordDialog />);
    const pending = startLockedOpen();

    await userEvent.type(field(await dialog()), '{Escape}');

    expect(await pending).toBeNull();
    expect(b.OpenFileWithPassword).not.toHaveBeenCalled();
  });

  test('an unsupported handler closes the dialog and rejects with that error', async () => {
    render(<PasswordDialog />);
    b.OpenFileWithPassword.mockRejectedValue(backendError('encrypted PDF: unsupported security handler'));
    const pending = startLockedOpen();
    const settled = pending.then(
      () => 'resolved',
      (err: unknown) => (err instanceof Error ? err.message : String(err)),
    );

    typeAndOpen(await dialog(), 'userpw');

    expect(await settled).toContain('unsupported security handler');
    await waitFor(() => expect(screen.queryByRole('dialog')).not.toBeInTheDocument());
  });
});
