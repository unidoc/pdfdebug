/**
 * The Object Source panel shows the Go error text of a failed GetObjectSource
 * call, unwrapped from the Wails JSON envelope, never the envelope itself or
 * an "Error:" prefix from stringifying the Error object.
 *
 * Run: cd frontend && npx vitest run src/components/ObjectInfoPanel.errorMessage.test.tsx
 */
import { render, screen } from '@testing-library/react';
import { describe, test, expect, vi, beforeEach } from 'vitest';
import { AppProvider, useAppDispatch, type AppAction } from '../hooks/useDocumentState';
import { ObjectSourcePanel } from './ObjectInfoPanel';

vi.mock('allotment', () => {
  function Pane({ children }: { children: React.ReactNode }) {
    return <div>{children}</div>;
  }
  function Allotment({ children }: { children: React.ReactNode }) {
    return <div>{children}</div>;
  }
  Allotment.Pane = Pane;
  return { Allotment };
});
vi.mock('allotment/dist/style.css', () => ({}));

const mockGetObjectSource = vi.fn();
vi.mock('../../bindings/unidoc-pdf-debugger/internal/pdfservice/pdfservice.js', () => ({
  GetObjectDetail: vi.fn(),
  GetObjectSource: (...args: unknown[]) => mockGetObjectSource(...args),
  CloseDocument: vi.fn(),
}));

const catalogNode = {
  id: 'root', label: 'Catalog', rawKey: '', nodeType: 'dict', valueType: '', hasChildren: true, childCount: 1, iconHint: 'catalog', error: '',
};

function DispatchHelper({ action }: { action: AppAction }) {
  const dispatch = useAppDispatch();
  dispatch(action);
  return null;
}

function renderSelected() {
  return render(
    <AppProvider>
      <DispatchHelper
        action={{
          type: 'OPEN_DOCUMENT',
          payload: { tabId: 'tab-1', fileName: 'test.pdf', filePath: '/path/to/test.pdf', rootNode: catalogNode, rootChildren: [] },
        }}
      />
      <DispatchHelper action={{ type: 'SELECT_NODE', payload: { nodeId: 'obj:0:5' } }} />
      <ObjectSourcePanel />
    </AppProvider>,
  );
}

beforeEach(() => {
  mockGetObjectSource.mockReset();
});

describe('object source error message', () => {
  test('a Wails envelope rejection shows only the Go error text', async () => {
    mockGetObjectSource.mockRejectedValue(
      new Error(JSON.stringify({ message: 'object 5 not found', cause: {}, kind: 'RuntimeError' })),
    );
    renderSelected();

    const el = await screen.findByTestId('object-source-error');
    expect(el.textContent).toBe('object 5 not found');
  });

  test('a plain Error rejection shows its message without an "Error:" prefix', async () => {
    mockGetObjectSource.mockRejectedValue(new Error('source read failed'));
    renderSelected();

    const el = await screen.findByTestId('object-source-error');
    expect(el.textContent).toBe('source read failed');
  });
});
