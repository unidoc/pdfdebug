/**
 * Command palette object index failure. A rejected GetObjectIndex shows an
 * error line in the results area with the extracted message instead of a
 * "no matches" line, leaves no unhandled rejection behind, and the next open
 * of the palette asks for the index again.
 *
 * Run: cd frontend && npx vitest run src/components/CommandPalette/CommandPalette.indexError.test.tsx
 */
import { render, screen, waitFor } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { describe, test, expect, vi, beforeEach, afterEach } from 'vitest';
import { AppProvider, useAppDispatch, type AppAction } from '../../hooks/useDocumentState';
import { CommandPalette } from './CommandPalette';
import { useCommandPalette } from '../../hooks/useCommandPalette';

const mockGetObjectIndex = vi.hoisted(() => vi.fn());

vi.mock('../../lib/platform', () => ({
  getPlatformModifier: () => 'Cmd',
  getShortcutHint: (key: string) => `Cmd+${key}`,
}));

vi.mock('../../../bindings/unidoc-pdf-debugger/internal/pdfservice/pdfservice.js', () => ({
  GetAncestorPath: vi.fn().mockResolvedValue([]),
  GetObjectIndex: (...args: unknown[]) => mockGetObjectIndex(...args),
  CloseDocument: vi.fn(),
}));

const catalog = {
  id: 'root', label: 'Catalog', rawKey: '', nodeType: 'dict', valueType: '', hasChildren: true, childCount: 0, iconHint: 'catalog', error: '',
};

const openTab: AppAction = {
  type: 'OPEN_DOCUMENT',
  payload: { tabId: 'tab-1', fileName: 'tab-1.pdf', filePath: '/tab-1.pdf', pageCount: 1, rootNode: catalog, rootChildren: [] },
};

function Harness() {
  const dispatch = useAppDispatch();
  useCommandPalette();
  return (
    <div>
      <button data-testid="bootstrap-open" onClick={() => dispatch(openTab)}>open</button>
      <CommandPalette />
    </div>
  );
}

function envelope(message: string): Error {
  return new Error(JSON.stringify({ message, cause: {}, kind: 'RuntimeError' }));
}

const unhandled: unknown[] = [];
const onUnhandled = (reason: unknown) => { unhandled.push(reason); };

beforeEach(() => {
  mockGetObjectIndex.mockReset();
  unhandled.length = 0;
  process.on('unhandledRejection', onUnhandled);
});

afterEach(() => {
  process.off('unhandledRejection', onUnhandled);
});

async function openPalette(user: ReturnType<typeof userEvent.setup>) {
  await user.keyboard('{Meta>}k{/Meta}');
  return screen.findByTestId('command-palette-input');
}

describe('object index failure', () => {
  test('shows the index error with the extracted message instead of the empty line', async () => {
    mockGetObjectIndex.mockRejectedValue(envelope('object walk failed'));
    const user = userEvent.setup();
    render(<AppProvider><Harness /></AppProvider>);
    await user.click(screen.getByTestId('bootstrap-open'));

    const input = await openPalette(user);
    await user.type(input, '5');

    const err = await screen.findByTestId('command-palette-index-error');
    expect(err.textContent).toContain('Object index could not be loaded: object walk failed');
    expect(err.textContent).not.toContain('RuntimeError');
    expect(screen.queryByTestId('command-palette-empty')).toBeNull();
  });

  test('leaves no unhandled rejection', async () => {
    mockGetObjectIndex.mockRejectedValue(new Error('object walk failed'));
    const user = userEvent.setup();
    render(<AppProvider><Harness /></AppProvider>);
    await user.click(screen.getByTestId('bootstrap-open'));

    await openPalette(user);
    await screen.findByTestId('command-palette-index-error');
    await new Promise((r) => setTimeout(r, 0));
    expect(unhandled).toEqual([]);
  });

  test('reopening the palette asks for the index again', async () => {
    mockGetObjectIndex
      .mockRejectedValueOnce(new Error('object walk failed'))
      .mockResolvedValue([{ objNum: 5, gen: 0, typeName: 'Font', free: false, reachable: true, nodeId: 'obj:0:5' }]);
    const user = userEvent.setup();
    render(<AppProvider><Harness /></AppProvider>);
    await user.click(screen.getByTestId('bootstrap-open'));

    await openPalette(user);
    await screen.findByTestId('command-palette-index-error');
    await user.keyboard('{Escape}');
    await waitFor(() => expect(screen.queryByTestId('command-palette-input')).toBeNull());

    const input = await openPalette(user);
    await waitFor(() => expect(mockGetObjectIndex).toHaveBeenCalledTimes(2));
    await user.type(input, '5');
    await waitFor(() => expect(screen.getAllByTestId('command-palette-row').length).toBeGreaterThan(0));
    expect(screen.queryByTestId('command-palette-index-error')).toBeNull();
  });
});
