import { useEffect, useRef, useState } from 'react';

/** これを過ぎても確定しなければ「機器の応答を待っています」と表示する */
export const SLOW_RESPONSE_THRESHOLD_MS = 3000;
/** 成功後、サーバーからの値の更新が追いつくまで新しい値を表示し続ける上限 */
export const CONFIRM_GRACE_MS = 3000;
/** 失敗の表示を消すまでの時間 */
export const ERROR_DISPLAY_MS = 10000;

type State =
  | { kind: 'idle' }
  | { kind: 'pending'; value: string; slow: boolean }
  | { kind: 'confirmed'; value: string }
  | { kind: 'failed'; message: string; baseValue: string | undefined };

export type PendingPropertyChange = {
  /** 表示すべき値。送信中は押した側の値、それ以外はサーバーの値 */
  displayValue: string | undefined;
  /** 送信中（確定待ち）。この間は新しい操作を受け付けない */
  isPending: boolean;
  /** 送信中のまま SLOW_RESPONSE_THRESHOLD_MS を過ぎた */
  isSlow: boolean;
  /** 失敗したときのメッセージ。値がその後変わったら（遅れて成功した等）消える */
  error: string | null;
  /** 値を変更する。送信中は無視する */
  change: (value: string) => void;
};

function errorMessage(error: unknown): string {
  if (error instanceof Error) return error.message;
  if (typeof error === 'string') return error;
  if (error && typeof error === 'object' && 'message' in error && typeof error.message === 'string') {
    return error.message;
  }
  return String(error);
}

/**
 * プロパティ変更（SET）を、押した瞬間に表示へ反映しつつ確定を待つためのフック。
 *
 * - 押した直後から新しい値を表示し、確定するまでは isPending を立てて操作をロックする
 * - 確定に時間がかかっていれば isSlow を立てる
 * - 失敗したら元の値に戻し、error を出す。その後サーバーの値が変われば error は消える
 */
export function usePendingPropertyChange(
  currentValue: string | undefined,
  send: (value: string) => Promise<void>,
): PendingPropertyChange {
  const [state, setState] = useState<State>({ kind: 'idle' });
  const pendingRef = useRef(false);
  const timerRef = useRef<ReturnType<typeof setTimeout> | null>(null);

  const clearTimer = () => {
    if (timerRef.current !== null) {
      clearTimeout(timerRef.current);
      timerRef.current = null;
    }
  };

  useEffect(() => clearTimer, []);

  const change = (value: string) => {
    if (pendingRef.current) return;
    if (value === currentValue) return;

    pendingRef.current = true;
    clearTimer();
    setState({ kind: 'pending', value, slow: false });
    timerRef.current = setTimeout(() => {
      setState(prev => (prev.kind === 'pending' ? { ...prev, slow: true } : prev));
    }, SLOW_RESPONSE_THRESHOLD_MS);

    const baseValue = currentValue;
    // send が同期的に例外を投げたり Promise 以外を返したりしても同じ経路で扱う
    new Promise<void>(resolve => resolve(send(value))).then(
      () => {
        pendingRef.current = false;
        clearTimer();
        setState({ kind: 'confirmed', value });
        timerRef.current = setTimeout(() => setState({ kind: 'idle' }), CONFIRM_GRACE_MS);
      },
      (error: unknown) => {
        pendingRef.current = false;
        clearTimer();
        setState({ kind: 'failed', message: errorMessage(error), baseValue });
        timerRef.current = setTimeout(() => setState({ kind: 'idle' }), ERROR_DISPLAY_MS);
      },
    );
  };

  switch (state.kind) {
    case 'pending':
      return { displayValue: state.value, isPending: true, isSlow: state.slow, error: null, change };
    case 'confirmed':
      return { displayValue: state.value, isPending: false, isSlow: false, error: null, change };
    case 'failed':
      return {
        displayValue: currentValue,
        isPending: false,
        isSlow: false,
        // 失敗後に値が変わった（遅れて成功した、他から操作された）なら失敗表示は出さない
        error: currentValue === state.baseValue ? state.message : null,
        change,
      };
    default:
      return { displayValue: currentValue, isPending: false, isSlow: false, error: null, change };
  }
}
