/**
 * EncryptionSection rendered directly from a summary: the rows in the CLI's
 * plain-text order, the optional rows, the crypt filter text and the /P format.
 *
 * Run: cd frontend && npx vitest run src/components/EncryptionSection.test.tsx
 */
import { render, screen } from '@testing-library/react';
import { describe, test, expect } from 'vitest';
import { EncryptionSection, type EncryptionSummaryData } from './EncryptionSection';

/** Returns the section's rows as [label, value] pairs and headings as [heading], in order. */
function sectionRows(): string[][] {
  const dl = screen.getByTestId('metadata-encryption').querySelector('dl');
  if (!dl) throw new Error('no <dl> in the section');
  const out: string[][] = [];
  for (const child of Array.from(dl.children)) {
    const dt = child.querySelector('dt');
    const dd = child.querySelector('dd');
    out.push(dt && dd ? [dt.textContent ?? '', dd.textContent ?? ''] : [child.textContent ?? '']);
  }
  return out;
}

describe('EncryptionSection', () => {
  test('lists every optional row in order', () => {
    const summary: EncryptionSummaryData = {
      encrypted: true,
      object: '7 0 R',
      filter: 'Standard',
      subFilter: 'adbe.x',
      v: 4,
      r: 4,
      cryptFilters: [
        { name: 'Bare' },
        { name: 'StdCF', cfm: 'AESV2' },
        { name: 'LenCF', length: 16 },
      ],
      stmF: 'StdCF',
      strF: 'Identity',
      eff: 'Bare',
      streamMethod: 'AESV2',
      stringMethod: 'Identity',
      fileMethod: 'None',
      p: 4,
      permissions: {
        print: true,
        modify: false,
        copy: false,
        annotate: false,
        fillForms: false,
        extractForAccessibility: false,
        assemble: false,
        printHighQuality: false,
      },
      authenticatedAs: 'owner',
      emptyPassword: false,
      warning: '/CF entry X is not a dictionary',
    };
    render(<EncryptionSection summary={summary} error={null} />);

    expect(sectionRows()).toEqual([
      ['Encrypted', 'yes'],
      ['Object', '7 0 R'],
      ['Filter', 'Standard'],
      ['SubFilter', 'adbe.x'],
      ['V', '4'],
      ['R', '4'],
      ['Crypt filters'],
      ['Bare', '(empty)'],
      ['StdCF', 'CFM AESV2'],
      ['LenCF', 'Length 16'],
      ['StmF', 'StdCF'],
      ['StrF', 'Identity'],
      ['EFF', 'Bare'],
      ['Stream method', 'AESV2'],
      ['String method', 'Identity'],
      ['File method', 'None'],
      ['P', '4 (0x00000004)'],
      ['Permissions'],
      ['print (bit 3)', 'allowed'],
      ['modify (bit 4)', 'denied'],
      ['copy (bit 5)', 'denied'],
      ['annotate (bit 6)', 'denied'],
      ['fill forms (bit 9)', 'denied'],
      ['extract for accessibility (bit 10)', 'denied'],
      ['assemble (bit 11)', 'denied'],
      ['high-quality print (bits 3, 12)', 'denied'],
      ['Authenticated as', 'owner password'],
      ['Warning', '/CF entry X is not a dictionary'],
    ]);
  });

  test('a summary without /P shows no P row and no permissions', () => {
    render(
      <EncryptionSection
        summary={{
          encrypted: true,
          object: '6 0 R',
          filter: 'Standard',
          v: 1,
          r: 2,
          streamMethod: 'RC4',
          stringMethod: 'RC4',
          fileMethod: 'RC4',
          encryptMetadata: true,
          p: null,
          permissions: null,
          authenticatedAs: 'user',
          emptyPassword: true,
          warning: '/P is missing or not an integer',
        }}
        error={null}
      />,
    );

    expect(sectionRows()).toEqual([
      ['Encrypted', 'yes'],
      ['Object', '6 0 R'],
      ['Filter', 'Standard'],
      ['V', '1'],
      ['R', '2'],
      ['Stream method', 'RC4'],
      ['String method', 'RC4'],
      ['File method', 'RC4'],
      ['EncryptMetadata', 'true'],
      ['Authenticated as', 'user password (empty)'],
      ['Warning', '/P is missing or not an integer'],
    ]);
  });
});
