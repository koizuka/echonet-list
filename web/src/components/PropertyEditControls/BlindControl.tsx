import { useRef, useState } from 'react';
import { AlertDialog, AlertDialogContent, AlertDialogDescription, AlertDialogFooter, AlertDialogHeader, AlertDialogTitle } from '@/components/ui/alert-dialog';
import { Button } from '@/components/ui/button';
import { getCurrentLocale } from '@/libs/languageHelper';

interface Props {
  position: number | undefined;
  disabled: boolean;
  name: string;
  apply: (position: number) => Promise<void>;
}

// Match the 16px thumb's travel, including the half-thumb inset at each end.
function positionAt(input: HTMLInputElement, x: number) {
  const { left, width } = input.getBoundingClientRect();
  if (width <= 16 || x < left || x > left + width) return undefined;
  return Math.max(0, Math.min(100, Math.round((x - left - 8) * 100 / (width - 16))));
}

export function BlindControl({ position, disabled, name, apply }: Props) {
  const ja = getCurrentLocale() === 'ja';
  const [draft, setDraft] = useState<number>();
  const [hover, setHover] = useState<number>();
  const active = useRef<number | undefined>(undefined);
  const cancelPointer = () => {
    active.current = undefined;
    setHover(undefined);
  };
  const [pending, setPending] = useState(false);
  const [failed, setFailed] = useState<number>();
  const locked = disabled || position == null || pending;
  const preview = locked ? draft : hover ?? draft;
  const label = (p: number) => {
    if (p === 50) return ja ? '全開' : 'Fully open';
    const direction = p < 50 ? (ja ? '下向き' : 'Down') : (ja ? '上向き' : 'Up');
    const opening = 2 * Math.min(p, 100 - p);
    return direction + ' ' + (opening ? opening + '%' : ja ? '全閉' : 'closed');
  };
  const submit = async (target: number | undefined) => {
    if (locked || target == null || draft == null) return;
    setHover(undefined);
    setDraft(target);
    if (target === position) return;
    setPending(true);
    setFailed(undefined);
    try {
      await apply(target);
      setDraft(undefined);
    } catch {
      setFailed(target);
    } finally {
      setPending(false);
    }
  };
  return <>
    <Button size="sm" variant="outline" disabled={locked} onClick={() => { setFailed(undefined); cancelPointer(); setDraft(position); }}>
      {ja ? '開閉を調整' : 'Adjust tilt'}
    </Button>
    <AlertDialog open={draft != null} onOpenChange={open => { if (!open && !pending) setDraft(undefined); }}>
      <AlertDialogContent>
        <AlertDialogHeader>
          <AlertDialogTitle>{name}</AlertDialogTitle>
          <AlertDialogDescription>
            {ja ? '現在の状態' : 'Current position'} · {position == null ? '—' : label(position)}
          </AlertDialogDescription>
        </AlertDialogHeader>
        <div className="space-y-3">
          <div className="relative pt-12">
            <output className="pointer-events-none absolute top-0 -translate-x-1/2 whitespace-nowrap rounded-md bg-foreground px-2 py-1 text-sm font-medium tabular-nums text-background"
              style={{ left: `clamp(4.5rem, ${preview ?? 50}%, 100% - 4.5rem)` }}>
              {preview != null && label(preview)}
              {preview === 50 ? ' 100%' : preview === 0 || preview === 100 ? ' 0%' : ''}
            </output>
            <div className="relative mx-2 flex h-11 items-center rounded-md has-[:focus-visible]:ring-2 has-[:focus-visible]:ring-ring">
              <div className="h-1.5 w-full rounded-full bg-muted-foreground/30" />
              <div className="absolute left-1/2 h-3 w-px bg-muted-foreground" />
              <div className="absolute size-4 -translate-x-1/2 rounded-full border-2 border-background bg-teal-600 shadow"
                style={{ left: (preview ?? 50) + '%' }} />
              <input type="range" dir="ltr" className="absolute -inset-x-2 h-full w-[calc(100%+1rem)] cursor-pointer touch-pan-y opacity-0 disabled:cursor-default"
                aria-label={ja ? '羽根の角度' : 'Slat tilt'}
                aria-valuetext={preview != null ? label(preview) : undefined}
                min={0} max={100} step={1} value={preview ?? 50} disabled={locked}
                onPointerDown={event => {
                  if (locked || !event.isPrimary || event.button !== 0) return;
                  event.preventDefault();
                  event.currentTarget.focus({ preventScroll: true });
                  event.currentTarget.setPointerCapture(event.pointerId);
                  active.current = event.pointerId;
                  setHover(positionAt(event.currentTarget, event.clientX));
                }}
                onPointerMove={event => {
                  if (locked || !event.isPrimary) return;
                  if (active.current === event.pointerId || (active.current == null && event.pointerType === 'mouse')) {
                    setHover(positionAt(event.currentTarget, event.clientX));
                  }
                }}
                onPointerLeave={() => { if (active.current == null) setHover(undefined); }}
                onPointerCancel={cancelPointer}
                onLostPointerCapture={cancelPointer}
                onBlur={cancelPointer}
                onPointerUp={event => {
                  if (active.current !== event.pointerId) return;
                  cancelPointer();
                  const rect = event.currentTarget.getBoundingClientRect();
                  if (event.clientY < rect.top - 32 || event.clientY > rect.bottom + 32) return;
                  void submit(positionAt(event.currentTarget, event.clientX));
                }}
                onKeyDown={cancelPointer}
                onChange={event => {
                  if (active.current == null) setDraft(event.target.valueAsNumber);
                }} />
            </div>
          </div>
          <p className="text-center text-xs text-muted-foreground">
            {ja ? 'クリック、またはドラッグして指を離すと動きます。' : 'Click or release after dragging to move the blind.'}
          </p>
          <div className="flex justify-between gap-1">
            {[0, 50, 100].map(p => <Button key={p} size="sm" variant={draft === p ? 'default' : 'outline'}
              disabled={locked} onClick={() => setDraft(p)}>{label(p)}</Button>)}
          </div>
        </div>
        {failed != null && failed === draft && position !== failed && <p role="alert">{ja ? '反映を確認できません。現在の状態を確認してください。' : 'Could not confirm the change. Check the current position.'}</p>}
        <AlertDialogFooter>
          <Button variant="outline" disabled={pending} onClick={() => setDraft(undefined)}>{ja ? 'キャンセル' : 'Cancel'}</Button>
          <Button disabled={locked || draft === position} onClick={() => submit(draft)}>
            {pending ? (ja ? '確認中…' : 'Checking…') : (ja ? '適用' : 'Apply')}
          </Button>
        </AlertDialogFooter>
      </AlertDialogContent>
    </AlertDialog>
  </>;
}
