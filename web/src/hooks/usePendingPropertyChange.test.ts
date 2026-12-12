import { describe, it, expect, vi, beforeEach, afterEach } from 'vitest';
import { renderHook, act } from '@testing-library/react';
import {
  usePendingPropertyChange,
  SLOW_RESPONSE_THRESHOLD_MS,
  CONFIRM_GRACE_MS,
  ERROR_DISPLAY_MS,
} from './usePendingPropertyChange';

type Deferred = { resolve: () => void; reject: (e: unknown) => void };

function setup(initialValue: string | undefined) {
  const deferreds: Deferred[] = [];
  const send = vi.fn((_value: string) => new Promise<void>((resolve, reject) => {
    deferreds.push({ resolve, reject });
  }));
  const hook = renderHook(
    ({ value }) => usePendingPropertyChange(value, send),
    { initialProps: { value: initialValue } },
  );
  return { hook, send, deferreds };
}

describe('usePendingPropertyChange', () => {
  beforeEach(() => {
    vi.useFakeTimers();
  });
  afterEach(() => {
    vi.useRealTimers();
  });

  it('shows the requested value immediately while pending', () => {
    const { hook, send } = setup('off');

    act(() => { hook.result.current.change('on'); });

    expect(send).toHaveBeenCalledWith('on');
    expect(hook.result.current.displayValue).toBe('on');
    expect(hook.result.current.isPending).toBe(true);
    expect(hook.result.current.isSlow).toBe(false);
    expect(hook.result.current.error).toBeNull();
  });

  it('marks the change as slow after the threshold', () => {
    const { hook } = setup('off');

    act(() => { hook.result.current.change('on'); });
    act(() => { vi.advanceTimersByTime(SLOW_RESPONSE_THRESHOLD_MS - 1); });
    expect(hook.result.current.isSlow).toBe(false);
    act(() => { vi.advanceTimersByTime(1); });
    expect(hook.result.current.isSlow).toBe(true);
    expect(hook.result.current.isPending).toBe(true);
  });

  it('ignores further changes while pending (locked until settled)', () => {
    const { hook, send } = setup('off');

    act(() => { hook.result.current.change('on'); });
    act(() => { hook.result.current.change('off'); });
    act(() => { hook.result.current.change('on'); });

    expect(send).toHaveBeenCalledTimes(1);
    expect(hook.result.current.displayValue).toBe('on');
  });

  it('keeps showing the new value after success until the server value catches up', async () => {
    const { hook, deferreds } = setup('off');

    act(() => { hook.result.current.change('on'); });
    await act(async () => { deferreds[0].resolve(); });

    // 応答は来たが、プロパティ変更通知はまだ（currentValue は 'off' のまま）
    expect(hook.result.current.isPending).toBe(false);
    expect(hook.result.current.displayValue).toBe('on');

    hook.rerender({ value: 'on' });
    expect(hook.result.current.displayValue).toBe('on');
    expect(hook.result.current.error).toBeNull();
  });

  it('falls back to the server value if it never catches up after success', async () => {
    const { hook, deferreds } = setup('off');

    act(() => { hook.result.current.change('on'); });
    await act(async () => { deferreds[0].resolve(); });
    act(() => { vi.advanceTimersByTime(CONFIRM_GRACE_MS); });

    expect(hook.result.current.displayValue).toBe('off');
  });

  it('reverts and reports an error on failure', async () => {
    const { hook, deferreds } = setup('off');

    act(() => { hook.result.current.change('on'); });
    await act(async () => { deferreds[0].reject(new Error('Request req-1 timed out')); });

    expect(hook.result.current.isPending).toBe(false);
    expect(hook.result.current.isSlow).toBe(false);
    expect(hook.result.current.displayValue).toBe('off');
    expect(hook.result.current.error).toBe('Request req-1 timed out');
  });

  it('accepts server error objects with a message field', async () => {
    const { hook, deferreds } = setup('off');

    act(() => { hook.result.current.change('on'); });
    await act(async () => {
      deferreds[0].reject({ code: 'ECHONET_COMMUNICATION_ERROR', message: 'no response' });
    });

    expect(hook.result.current.error).toBe('no response');
  });

  it('clears the error when the value later changes (late success via notification)', async () => {
    const { hook, deferreds } = setup('off');

    act(() => { hook.result.current.change('on'); });
    await act(async () => { deferreds[0].reject(new Error('timed out')); });
    expect(hook.result.current.error).not.toBeNull();

    hook.rerender({ value: 'on' });
    expect(hook.result.current.error).toBeNull();
    expect(hook.result.current.displayValue).toBe('on');
  });

  it('clears the error after a while', async () => {
    const { hook, deferreds } = setup('off');

    act(() => { hook.result.current.change('on'); });
    await act(async () => { deferreds[0].reject(new Error('timed out')); });
    act(() => { vi.advanceTimersByTime(ERROR_DISPLAY_MS); });

    expect(hook.result.current.error).toBeNull();
  });

  it('allows a new change after failure and clears the previous error', async () => {
    const { hook, send, deferreds } = setup('off');

    act(() => { hook.result.current.change('on'); });
    await act(async () => { deferreds[0].reject(new Error('timed out')); });

    act(() => { hook.result.current.change('on'); });
    expect(send).toHaveBeenCalledTimes(2);
    expect(hook.result.current.error).toBeNull();
    expect(hook.result.current.isPending).toBe(true);
  });

  it('does not send when the requested value equals the current value', () => {
    const { hook, send } = setup('on');

    act(() => { hook.result.current.change('on'); });

    expect(send).not.toHaveBeenCalled();
    expect(hook.result.current.isPending).toBe(false);
  });

  it('drops the optimistic override as soon as the server value catches up', async () => {
    const { hook, deferreds } = setup('off');

    act(() => { hook.result.current.change('on'); });
    await act(async () => { deferreds[0].resolve(); });
    hook.rerender({ value: 'on' });

    // 猶予時間内でも、その後のサーバーの更新はそのまま表示する
    hook.rerender({ value: 'off' });
    expect(hook.result.current.displayValue).toBe('off');
  });

  it('drops the override immediately when the server value already matched at success', async () => {
    const { hook, deferreds } = setup('off');

    act(() => { hook.result.current.change('on'); });
    hook.rerender({ value: 'on' }); // 通知が応答より先に届いた
    await act(async () => { deferreds[0].resolve(); });

    hook.rerender({ value: 'off' });
    expect(hook.result.current.displayValue).toBe('off');
  });

  it('accepts a change back to the original value during the grace window', async () => {
    const { hook, send, deferreds } = setup('off');

    act(() => { hook.result.current.change('on'); });
    await act(async () => { deferreds[0].resolve(); });
    // サーバーの値はまだ 'off' のまま、表示は 'on'

    act(() => { hook.result.current.change('off'); });
    expect(send).toHaveBeenCalledTimes(2);
    expect(send).toHaveBeenLastCalledWith('off');
    expect(hook.result.current.displayValue).toBe('off');
  });

  it('does not resurrect a stale error when the value returns to the original', async () => {
    const { hook, deferreds } = setup('off');

    act(() => { hook.result.current.change('on'); });
    await act(async () => { deferreds[0].reject(new Error('timed out')); });

    hook.rerender({ value: 'on' });
    hook.rerender({ value: 'off' });
    expect(hook.result.current.error).toBeNull();
  });
});
