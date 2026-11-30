/**
 * mapErrorMessage unit tests -- pure function, lowest viable test layer.
 * Covers the error keyword -> user-friendly message mapping, the error kinds
 * and the short reload failure reasons.
 */
import { describe, test, expect, vi } from 'vitest';
import { mapErrorMessage, openErrorKind, openFileOrAskPassword } from './usePDFService';
import { currentPasswordRequest } from '../lib/passwordPrompt';
import { OpenFile } from '../../bindings/unidoc-pdf-debugger/internal/pdfservice/pdfservice.js';
import { reloadFailureReason } from '../lib/reloadDocument';

// Mock Wails bindings
vi.mock(
  '../../bindings/unidoc-pdf-debugger/internal/pdfservice/pdfservice.js',
  () => ({
    OpenFile: vi.fn(),
    GetTreeRoot: vi.fn(),
    GetChildren: vi.fn(),
    CloseDocument: vi.fn(),
    OpenFileDialog: vi.fn(),
    OpenFileWithPassword: vi.fn(),
    RecordRecentFile: vi.fn(),
  })
);

describe('mapErrorMessage', () => {
  test('maps password required to the needs-a-password message', () => {
    expect(mapErrorMessage('encrypted PDF: password required')).toBe(
      'This PDF is encrypted and needs a password.'
    );
  });

  test('maps wrong password to the wrong-password message', () => {
    expect(mapErrorMessage('encrypted PDF: wrong password')).toBe(
      'This PDF could not be opened. The password is wrong.'
    );
  });

  test('maps an unsupported security handler to the unsupported-encryption message', () => {
    expect(mapErrorMessage('encrypted PDF: unsupported security handler: Adobe.PubSec')).toBe(
      'This PDF could not be opened. It uses an encryption method pdfdebug does not support.'
    );
  });

  test('maps "malformed" keyword to damaged message', () => {
    expect(mapErrorMessage('malformed PDF structure')).toBe(
      'This PDF could not be opened. The file appears to be damaged or corrupt.'
    );
  });

  test('maps "not found" keyword to missing file message', () => {
    expect(mapErrorMessage('file not found at path')).toBe(
      'The file could not be found. It may have been moved or deleted.'
    );
  });

  test('returns generic message for unknown errors', () => {
    expect(mapErrorMessage('something unexpected')).toBe(
      'This PDF could not be opened. An unexpected error occurred.'
    );
  });

  test('a permission error is not reported as a damaged file', () => {
    expect(mapErrorMessage('open /home/u/report.pdf: permission denied')).toBe(
      'This PDF could not be opened. An unexpected error occurred.'
    );
  });

  test('matching is case-insensitive', () => {
    expect(mapErrorMessage('Malformed')).toBe(
      'This PDF could not be opened. The file appears to be damaged or corrupt.'
    );
  });
});

describe('openErrorKind', () => {
  test.each([
    ['encrypted PDF: password required', 'passwordRequired'],
    ['encrypted PDF: wrong password', 'wrongPassword'],
    ['encrypted PDF: unsupported security handler', 'unsupportedEncryption'],
    ['encrypted PDF: unsupported security handler: filter Adobe.PubSec', 'unsupportedEncryption'],
  ])('"%s" is %s', (raw, kind) => {
    expect(openErrorKind(raw)).toBe(kind);
  });

  test('a malformed PDF whose detail mentions a password stays malformed', () => {
    expect(openErrorKind('malformed PDF: validate owner password: bad /O length')).toBe('malformed');
  });
});

describe('reloadFailureReason', () => {
  test.each([
    ['encrypted PDF: password required', 'file needs a password'],
    ['encrypted PDF: wrong password', 'wrong password'],
    ['encrypted PDF: unsupported security handler', 'file uses an unsupported encryption method'],
  ])('"%s" is "%s"', (raw, reason) => {
    expect(reloadFailureReason(raw)).toBe(reason);
  });
});

describe('openFileOrAskPassword', () => {
  test('rejects when OpenFile resolves no document', async () => {
    vi.mocked(OpenFile).mockResolvedValueOnce(null as never);

    await expect(openFileOrAskPassword('/docs/a.pdf')).rejects.toThrow('Failed to open PDF file');
    expect(currentPasswordRequest()).toBeNull();
  });
});
