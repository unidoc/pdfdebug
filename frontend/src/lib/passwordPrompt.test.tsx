/**
 * requestPassword queues password requests for the one mounted PasswordDialog:
 * it resolves with the submitted value, or null on cancel, shows one request
 * at a time in the order they were made, and stays on a request while its
 * password is tried.
 *
 * Run: cd frontend && npx vitest run src/lib/passwordPrompt.test.tsx
 */
import { render, screen, fireEvent, waitFor, within, act } from '@testing-library/react';
import { describe, test, expect } from 'vitest';
import { requestPassword } from './passwordPrompt';
import { PasswordDialog } from '../components/PasswordDialog';

function submit(value: string) {
  const d = screen.getByRole('dialog');
  const input = d.querySelector('input') as HTMLInputElement;
  fireEvent.change(input, { target: { value } });
  fireEvent.click(within(d).getByRole('button', { name: 'Open' }));
}

function ask(fileName: string): Promise<string | null> {
  let p!: Promise<string | null>;
  act(() => {
    p = requestPassword(fileName);
  });
  return p;
}

describe('requestPassword', () => {
  test('resolves with the submitted value', async () => {
    render(<PasswordDialog />);
    const answer = ask('a.pdf');

    await screen.findByRole('dialog');
    submit('secret-a');

    expect(await answer).toBe('secret-a');
  });

  test('resolves null on Cancel', async () => {
    render(<PasswordDialog />);
    const answer = ask('a.pdf');

    fireEvent.click(within(await screen.findByRole('dialog')).getByRole('button', { name: 'Cancel' }));

    expect(await answer).toBeNull();
  });

  test('two requests are shown one after the other, in order', async () => {
    render(<PasswordDialog />);
    const first = ask('first.pdf');
    const second = ask('second.pdf');

    const d = await screen.findByRole('dialog');
    expect(d).toHaveTextContent('first.pdf');
    expect(d).not.toHaveTextContent('second.pdf');
    expect(screen.getAllByRole('dialog')).toHaveLength(1);

    submit('one');
    expect(await first).toBe('one');

    await waitFor(() => expect(screen.getByRole('dialog')).toHaveTextContent('second.pdf'));
    expect(screen.getAllByRole('dialog')).toHaveLength(1);
    submit('two');
    expect(await second).toBe('two');
  });

  test('the field starts empty for the next request', async () => {
    render(<PasswordDialog />);
    const first = ask('first.pdf');
    const second = ask('second.pdf');

    await screen.findByRole('dialog');
    submit('typed-for-first');
    await first;

    await waitFor(() => expect(screen.getByRole('dialog')).toHaveTextContent('second.pdf'));
    expect((screen.getByRole('dialog').querySelector('input') as HTMLInputElement).value).toBe('');
    fireEvent.click(within(screen.getByRole('dialog')).getByRole('button', { name: 'Cancel' }));
    expect(await second).toBeNull();
  });

  test('the dialog stays on a file while its password is tried and asks again there on a miss', async () => {
    render(<PasswordDialog />);
    let finishTry!: (error: string | undefined) => void;
    const tried: string[] = [];
    let first!: Promise<string | null>;
    act(() => {
      first = requestPassword('first.pdf', (pw) => {
        tried.push(pw);
        return new Promise((r) => {
          finishTry = r;
        });
      });
    });
    const second = ask('second.pdf');

    await screen.findByRole('dialog');
    submit('wrong');

    const d = screen.getByRole('dialog');
    expect(d).toHaveTextContent('first.pdf');
    expect(d.querySelector('input')).toBeDisabled();
    expect(within(d).getByRole('button', { name: 'Open' })).toBeDisabled();
    fireEvent.keyDown(d, { key: 'Escape' });
    expect(screen.getByRole('dialog')).toHaveTextContent('first.pdf');

    await act(async () => finishTry('Wrong password'));
    const retry = screen.getByRole('dialog');
    expect(retry).toHaveTextContent('first.pdf');
    expect(retry).toHaveTextContent('Wrong password');
    expect((retry.querySelector('input') as HTMLInputElement).value).toBe('');
    expect(retry.querySelector('input')).toHaveFocus();

    submit('right');
    await act(async () => finishTry(undefined));
    expect(await first).toBe('right');
    expect(tried).toEqual(['wrong', 'right']);

    await waitFor(() => expect(screen.getByRole('dialog')).toHaveTextContent('second.pdf'));
    fireEvent.click(within(screen.getByRole('dialog')).getByRole('button', { name: 'Cancel' }));
    expect(await second).toBeNull();
  });

  test('a rejected attempt ends the request with its error', async () => {
    render(<PasswordDialog />);
    let answer!: Promise<string | null>;
    act(() => {
      answer = requestPassword('a.pdf', () => Promise.reject(new Error('unsupported')));
    });
    const settled = answer.then(() => 'resolved', (err: unknown) => (err as Error).message);

    await screen.findByRole('dialog');
    submit('pw');

    expect(await settled).toBe('unsupported');
    await waitFor(() => expect(screen.queryByRole('dialog')).not.toBeInTheDocument());
  });

  test('unmounting the dialog leaves a request whose password is being tried to its attempt', async () => {
    const { unmount } = render(<PasswordDialog />);
    let finishTry!: (error: string | undefined) => void;
    let answer!: Promise<string | null>;
    act(() => {
      answer = requestPassword('a.pdf', () => new Promise((r) => {
        finishTry = r;
      }));
    });
    await screen.findByRole('dialog');
    submit('pw');
    await waitFor(() => expect(screen.getByRole('dialog').querySelector('input')).toBeDisabled());

    unmount();
    finishTry(undefined);

    expect(await answer).toBe('pw');
  });
});
