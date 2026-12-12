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

  // サーバーの値の変化に合わせて状態を片付ける（描画中の state 調整。React 公式の推奨パターン）
  // - 成功後: サーバーの値が追いついたら、上書き表示をやめてサーバーの値に従う
  // - 失敗後: 値が一度でも変わったら（遅れて成功した等）失敗状態を消す。元の値に戻っても復活させない
  if (
    (state.kind === 'confirmed' && currentValue === state.value) ||
    (state.kind === 'failed' && currentValue !== state.baseValue)
  ) {
    setState({ kind: 'idle' });
  }

  let view: Omit<PendingPropertyChange, 'change'>;
  switch (state.kind) {
    case 'pending':
      view = { displayValue: state.value, isPending: true, isSlow: state.slow, error: null };
      break;
    case 'confirmed':
      view = currentValue === state.value
        ? { displayValue: currentValue, isPending: false, isSlow: false, error: null }
        : { displayValue: state.value, isPending: false, isSlow: false, error: null };
      break;
    case 'failed':
      view = {
        displayValue: currentValue,
        isPending: false,
        isSlow: false,
        error: currentValue === state.baseValue ? state.message : null,
      };
      break;
    default:
      view = { displayValue: currentValue, isPending: false, isSlow: false, error: null };
  }

  const change = (value: string) => {
    if (pendingRef.current) return;
    // 表示中の値と比べる（成功直後でサーバーの値が追いついていない間も、表示と逆の操作は受け付ける）
    if (value === view.displayValue) return;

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

  return { ...view, change };
}
