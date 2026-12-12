import { AlertCircle, LoaderCircle } from 'lucide-react';
import { getCurrentLocale } from '@/libs/languageHelper';

const messages = {
  en: { sending: 'Sending…', waiting: 'Waiting for device…', failed: 'Failed' },
  ja: { sending: '送信中…', waiting: '機器の応答待ち…', failed: '失敗' },
};

type PropertyChangeStatusProps = {
  /** 送信中（確定待ち） */
  pending?: boolean;
  /** 送信中のまま時間がかかっている */
  slow?: boolean;
  /** 失敗したときのメッセージ */
  error?: string | null;
  /** 文字を出さずアイコンだけにする（ダッシュボード等の狭い場所） */
  compact?: boolean;
  testId?: string;
};

/**
 * プロパティ変更の送信中・応答待ち・失敗を、操作部品の横に小さく表示する
 */
export function PropertyChangeStatus({ pending = false, slow = false, error = null, compact = false, testId }: PropertyChangeStatusProps) {
  const texts = messages[getCurrentLocale()];

  if (pending) {
    const label = slow ? texts.waiting : texts.sending;
    return (
      <output
        className="inline-flex items-center gap-1 text-xs text-muted-foreground"
        title={label}
        data-testid={testId ? `${testId}-pending` : undefined}
      >
        <LoaderCircle className="h-3.5 w-3.5 animate-spin" aria-hidden="true" />
        {/* 応答待ちが長引いたときだけ文字を見せる（狭い場所ではアイコンのみ） */}
        <span
          className={compact || !slow ? 'sr-only' : undefined}
          data-testid={testId && slow ? `${testId}-slow` : undefined}
        >
          {label}
        </span>
      </output>
    );
  }

  if (error) {
    return (
      <span
        role="alert"
        className="inline-flex items-center gap-1 text-xs text-destructive"
        title={error}
        data-testid={testId ? `${testId}-error` : undefined}
      >
        <AlertCircle className="h-3.5 w-3.5" aria-hidden="true" />
        <span className={compact ? 'sr-only' : undefined}>{texts.failed}</span>
      </span>
    );
  }

  return null;
}
