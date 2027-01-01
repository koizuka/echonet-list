import { expect, it } from 'vitest';
import { meterCards } from './meter';

it('collapses only matching gateway pairs within this tab', () => {
  const temp = { id: undefined, lastSeen: '', meterName: 'A', ip: 'localhost', eoj: '0011:1', name: 'T', properties: {} };
  const humidity = { ...temp, eoj: '0012:1' };
  const other = { ...humidity, ip: 'other' };
  expect(meterCards([humidity, temp, other])).toEqual([temp, other]);
  expect(meterCards([humidity])).toEqual([humidity]);
});
