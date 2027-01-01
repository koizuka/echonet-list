import { getCurrentLocale } from './languageHelper';

export function commandErrorMessage(error: unknown): string {
  if (error && typeof error === 'object') {
    if ('code' in error && error.code === 'CHANGE_UNCONFIRMED') {
      return getCurrentLocale() === 'ja'
        ? 'SwitchBotで変更を確認できませんでした。最後に取得した状態を表示しています。'
        : 'SwitchBot did not confirm the change. Showing the last reported state.';
    }
    if ('message' in error && typeof error.message === 'string') return error.message;
    return getCurrentLocale() === 'ja' ? 'エラーの詳細がありません。' : 'No error details available.';
  }
  return String(error);
}
