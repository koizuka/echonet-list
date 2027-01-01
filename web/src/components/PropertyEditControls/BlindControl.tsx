import { ERROR_DISPLAY_MS } from '@/hooks/usePendingPropertyChange';
import { useEffect, useRef, useState } from 'react';
import { Button } from '@/components/ui/button';
import { getCurrentLocale } from '@/libs/languageHelper';

interface Props {
  position: number | undefined;
  disabled: boolean;
  name: string;
  apply: (position: number) => Promise<void>;
}

// The 16px thumb travels between two 8px insets.
function positionAt(track: HTMLElement, x: number, y: number) {
  const { left, width, top, bottom } = track.getBoundingClientRect();
  if (width <= 16 || x < left || x > left + width || y < top - 32 || y > bottom + 32) return undefined;
  return Math.max(0, Math.min(100, Math.round((x - left - 8) * 100 / (width - 16))));
}

export function BlindControl({ position, disabled, name, apply }: Props) {
  const ja = getCurrentLocale() === 'ja';
  const [draft, setDraft] = useState<number>();
  const [hover, setHover] = useState<number>();
  const [pending, setPending] = useState<number>();
  const [failed, setFailed] = useState<number>();
  const input = useRef<HTMLInputElement>(null);
  useEffect(() => {
    if (failed == null) return;
    const timer = setTimeout(() => setFailed(undefined), ERROR_DISPLAY_MS);
    return () => clearTimeout(timer);
  }, [failed]);
  const active = useRef<number | undefined>(undefined);
  const locked = disabled || position == null || pending != null;
  const preview = locked ? position : hover ?? draft ?? position;
  const label = (p: number) => {
    if (p === 50) return ja ? '全開' : 'Fully open';
    const direction = p < 50 ? (ja ? '下向き' : 'Down') : (ja ? '上向き' : 'Up');
    const opening = 2 * Math.min(p, 100 - p);
    return direction + ' ' + (opening ? opening + '%' : ja ? '全閉' : 'closed');
  };
  const cancelPointer = () => {
    active.current = undefined;
    setHover(undefined);
  };
  const submit = async (target?: number) => {
    if (locked || target == null) return;
    setDraft(undefined);
    setFailed(undefined);
    if (target === position) return;
    setPending(target);
    try {
      await apply(target);
    } catch {
      setFailed(target);
    } finally {
      setPending(undefined);
    }
  };

  return <div className="w-full">
    <div className="flex items-center justify-between gap-1 text-xs">
      <span className="text-muted-foreground">{ja ? '開閉操作' : 'Tilt control'}</span>
      <output className="font-medium tabular-nums">
        {pending != null ? (ja ? '確認中…' : 'Checking…') : preview == null ? '—' : label(preview)}
        {pending == null && (preview === 50 ? ' 100%' : preview === 0 || preview === 100 ? ' 0%' : '')}
      </output>
    </div>
    <div className="relative flex h-11 touch-pan-y items-center rounded-md px-2 has-[:focus-visible]:ring-2 has-[:focus-visible]:ring-ring cursor-pointer has-[:disabled]:cursor-default"
      onPointerDown={event => {
        if (locked || !event.isPrimary || event.button !== 0) return;
        if (event.pointerType === 'mouse') event.preventDefault();
        input.current?.focus({ preventScroll: true });
        event.currentTarget.setPointerCapture(event.pointerId);
        active.current = event.pointerId;
        setHover(positionAt(event.currentTarget, event.clientX, event.clientY));
      }}
      onPointerMove={event => {
        if (locked || !event.isPrimary) return;
        if (active.current === event.pointerId || (active.current == null && event.pointerType === 'mouse')) {
          setHover(positionAt(event.currentTarget, event.clientX, event.clientY));
        }
      }}
      onPointerLeave={() => { if (active.current == null) setHover(undefined); }}
      onPointerCancel={cancelPointer}
      onLostPointerCapture={cancelPointer}
      onPointerUp={event => {
        if (active.current !== event.pointerId) return;
        cancelPointer();
        void submit(positionAt(event.currentTarget, event.clientX, event.clientY));
      }}>
      <div className="relative h-1.5 w-full rounded-full bg-muted-foreground/25">
        <div className="absolute left-1/2 top-1/2 h-3 w-px -translate-y-1/2 bg-muted-foreground" />
        {preview != null && <div className="absolute top-1/2 size-4 -translate-x-1/2 -translate-y-1/2 rounded-full border-2 border-background bg-teal-600 shadow"
          style={{ left: preview + '%' }} />}
      </div>
      <input ref={input} type="range" className="pointer-events-none absolute inset-0 h-full w-full opacity-0"
        aria-label={name + (ja ? ' 羽根の角度' : ' Slat tilt')}
        aria-valuetext={preview != null ? label(preview) : undefined}
        min={0} max={100} step={1} value={preview ?? 50} disabled={locked}
        onKeyDown={event => {
          cancelPointer();
          if (event.key === 'Escape') setDraft(undefined);
        }}
        onChange={event => setDraft(event.target.valueAsNumber)} />
    </div>
    <div className="flex justify-between gap-1">
      {[0, 50, 100].map(p => <Button key={p} size="sm" className="h-6 px-1 text-xs" variant={draft === p ? 'secondary' : 'ghost'}
        disabled={locked} onClick={() => setDraft(p)}>{label(p)}</Button>)}
    </div>
    {failed != null && position !== failed && <p role="alert" className="text-xs text-destructive">{ja ? '反映を確認できません。現在の状態を確認してください。' : 'Could not confirm the change. Check the current position.'}</p>}
    {!locked && draft != null && draft !== position && <div className="mt-1 flex justify-end gap-2">
      <Button size="sm" variant="outline" onClick={() => setDraft(undefined)}>{ja ? 'キャンセル' : 'Cancel'}</Button>
      <Button size="sm" onClick={() => submit(draft)}>{ja ? '適用' : 'Apply'}</Button>
    </div>}
  </div>;
}
