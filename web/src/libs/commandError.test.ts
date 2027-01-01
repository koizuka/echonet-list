import { expect, it, vi } from 'vitest';
import { commandErrorMessage } from './commandError';
import { getCurrentLocale } from './languageHelper';

vi.mock('./languageHelper', () => ({ getCurrentLocale: vi.fn(() => 'en') }));

it('shows request error text instead of stringifying the object', () => {
  expect(commandErrorMessage({ code: 'OTHER', message: 'device busy' })).toBe('device busy');
  expect(commandErrorMessage(new Error('timeout'))).toBe('timeout');
  expect(commandErrorMessage({})).not.toContain('[object Object]');
});

it('explains unconfirmed changes in the current language', () => {
  const error = { code: 'CHANGE_UNCONFIRMED', message: 'unconfirmed' };
  expect(commandErrorMessage(error)).toContain('last reported state');
  vi.mocked(getCurrentLocale).mockReturnValueOnce('ja');
  expect(commandErrorMessage(error)).toContain('最後に取得した状態');
});

it.each([null, undefined])('localizes missing details for %s', value => {
  expect(commandErrorMessage(value)).toBe('No error details available.');
  vi.mocked(getCurrentLocale).mockReturnValueOnce('ja');
  expect(commandErrorMessage(value)).toBe('エラーの詳細がありません。');
});
