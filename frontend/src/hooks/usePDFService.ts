/**
 * @file PDF service layer. Wraps Wails-generated bindings with
 * user-friendly error mapping and a structured open-file workflow.
 */
import { OpenFile, OpenFileWithPassword, GetTreeRoot, GetChildren, CloseDocument, OpenFileDialog as _OpenFileDialog, RecordRecentFile } from '../../bindings/unidoc-pdf-debugger/internal/pdfservice/pdfservice.js';
import type { TreeNode } from './useDocumentState';
import { requestPassword } from '../lib/passwordPrompt';
import { extractErrorMessage } from '../lib/extractErrorMessage';

/** Failure category of a raw backend open error. */
export type OpenErrorKind =
  | 'pdfOnly'
  | 'passwordRequired'
  | 'wrongPassword'
  | 'unsupportedEncryption'
  | 'malformed'
  | 'notFound'
  | 'unexpected';

/**
 * Classifies a raw backend open error. The one matcher behind both the open
 * error messages and the short reload failure reasons. The encryption kinds
 * match the backend's error texts exactly, so a malformed file whose detail
 * mentions a password stays malformed.
 */
export function openErrorKind(rawMessage: string): OpenErrorKind {
  if (/only.*pdf/i.test(rawMessage)) return 'pdfOnly';
  if (rawMessage.includes('encrypted PDF: password required')) return 'passwordRequired';
  if (rawMessage.includes('encrypted PDF: wrong password')) return 'wrongPassword';
  if (rawMessage.includes('encrypted PDF: unsupported security handler')) return 'unsupportedEncryption';
  if (/malformed/i.test(rawMessage)) return 'malformed';
  if (/not found/i.test(rawMessage)) return 'notFound';
  return 'unexpected';
}

/**
 * Map raw backend error strings to user-facing messages.
 * Matches common failure categories (encryption, malformed, not found).
 */
export function mapErrorMessage(rawMessage: string): string {
  switch (openErrorKind(rawMessage)) {
    case 'pdfOnly':
      return rawMessage;
    case 'passwordRequired':
      return 'This PDF is encrypted and needs a password.';
    case 'wrongPassword':
      return 'This PDF could not be opened. The password is wrong.';
    case 'unsupportedEncryption':
      return 'This PDF could not be opened. It uses an encryption method pdfdebug does not support.';
    case 'malformed':
      return 'This PDF could not be opened. The file appears to be damaged or corrupt.';
    case 'notFound':
      return 'The file could not be found. It may have been moved or deleted.';
    default:
      return 'This PDF could not be opened. An unexpected error occurred.';
  }
}

/**
 * Show the native OS file picker. Returns every path the user selected, or an
 * empty array if they cancelled. Multi-select is enabled so the dialog can
 * open multiple PDFs in one gesture (same UX as drag-drop of multiple files).
 */
export async function openFileDialog(): Promise<string[]> {
  const result = await _OpenFileDialog();
  if (!Array.isArray(result)) return [];
  return result;
}

/** Result of opening a PDF: document metadata plus the pre-fetched tree root. */
export interface OpenPDFResult {
  tabId: string;
  fileName: string;
  filePath: string;
  pageCount: number;
  fileSize: number;
  rootNode: TreeNode | null;
  rootChildren: TreeNode[] | null;
  warning: string | null;
}

/**
 * Adds a file the user opened as a tab to File > Open Recent. Called after a
 * successful user open only; reload and compare never record. A recording
 * failure does not affect the open, and the promise never rejects; awaiting it
 * keeps a run of records in order.
 */
export function recordRecentFile(path: string): Promise<void> {
  return Promise.resolve().then(() => RecordRecentFile(path)).catch(() => {});
}

/** Document metadata the open bindings return. */
type OpenedDocumentInfo = NonNullable<Awaited<ReturnType<typeof OpenFile>>>;

/** Text shown under the password field after a password that did not open the file. */
export const WRONG_PASSWORD_TEXT = 'Wrong password';

function baseName(path: string): string {
  return path.replace(/^.*[/\\]/, '');
}

/**
 * Asks for the password of the file at path and opens it with
 * OpenFileWithPassword while the dialog stays on the file, asking again under
 * "Wrong password" until it opens. Resolves null when the user cancels; any
 * other open error rejects. The password is passed to the binding call only.
 */
export async function openWithPasswordPrompt(path: string): Promise<OpenedDocumentInfo | null> {
  let opened: OpenedDocumentInfo | null = null;
  const password = await requestPassword(baseName(path), async (pw) => {
    try {
      const info = await OpenFileWithPassword(path, pw);
      if (!info) throw new Error('Failed to open PDF file');
      opened = info;
      return undefined;
    } catch (err) {
      if (openErrorKind(extractErrorMessage(err)) !== 'wrongPassword') throw err;
      return WRONG_PASSWORD_TEXT;
    }
  });
  return password === null ? null : opened;
}

/**
 * Opens the file at path with OpenFile. When the file needs a password, asks
 * for it through openWithPasswordPrompt. Resolves null when the user cancels
 * the password prompt.
 */
export async function openFileOrAskPassword(path: string): Promise<OpenedDocumentInfo | null> {
  try {
    const info = await OpenFile(path);
    if (!info) throw new Error('Failed to open PDF file');
    return info;
  } catch (err) {
    if (openErrorKind(extractErrorMessage(err)) !== 'passwordRequired') throw err;
  }
  return openWithPasswordPrompt(path);
}

// Fetches the tree root and first-level children of an opened document.
// Cleans up the backend document if tree fetching fails to avoid resource
// leaks.
async function withTree(docInfo: OpenedDocumentInfo): Promise<OpenPDFResult> {
  let rootNode: TreeNode | null = null;
  let rootChildren: TreeNode[] | null = null;
  try {
    rootNode = await GetTreeRoot(docInfo.tabId);
    rootChildren = (await GetChildren(docInfo.tabId, 'root')) as TreeNode[] | null;
  } catch (err) {
    CloseDocument(docInfo.tabId).catch(() => {});
    throw err;
  }
  return {
    tabId: docInfo.tabId,
    fileName: docInfo.fileName,
    filePath: docInfo.filePath,
    pageCount: docInfo.pageCount,
    fileSize: docInfo.fileSize,
    rootNode,
    rootChildren,
    warning: docInfo.error || null,
  };
}

/**
 * Open a PDF file at the given path, asking for its password when it needs
 * one, fetch its tree root and first-level children, and return a structured
 * result. Resolves null when the user cancels the password prompt.
 */
export async function openPDFFile(path: string): Promise<OpenPDFResult | null> {
  if (!path) {
    throw new Error('No file path provided');
  }
  const docInfo = await openFileOrAskPassword(path);
  return docInfo ? withTree(docInfo) : null;
}

/**
 * Asks for the password of the file at path, opens it and fetches its tree as
 * openPDFFile does. For a file the backend already reported as needing a
 * password. Resolves null when the user cancels.
 */
export async function openPDFFileWithPassword(path: string): Promise<OpenPDFResult | null> {
  const docInfo = await openWithPasswordPrompt(path);
  return docInfo ? withTree(docInfo) : null;
}
