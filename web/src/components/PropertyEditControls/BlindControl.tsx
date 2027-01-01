import { useState } from 'react';
import { AlertDialog, AlertDialogContent, AlertDialogDescription, AlertDialogFooter, AlertDialogHeader, AlertDialogTitle } from '@/components/ui/alert-dialog';
import { Button } from '@/components/ui/button';
import { getCurrentLocale } from '@/libs/languageHelper';

interface Props {
  position: number | undefined;
  disabled: boolean;
  name: string;
  apply: (position: number) => Promise<void>;
}

export function BlindControl({ position, disabled, name, apply }: Props) {
  const ja = getCurrentLocale() === 'ja';
  const [draft, setDraft] = useState<number>();
  const [pending, setPending] = useState(false);
  const [failed, setFailed] = useState<number>();
  const locked = disabled || position == null || pending;
  const label = (p: number) => {
    if (p === 50) return ja ? '全開' : 'Fully open';
    const direction = p < 50 ? (ja ? '下向き' : 'Down') : (ja ? '上向き' : 'Up');
    const opening = 2 * Math.min(p, 100 - p);
    return direction + ' ' + (opening ? opening + '%' : ja ? '全閉' : 'closed');
  };
  const submit = async () => {
    if (locked || draft == null || draft === position) return;
    setPending(true);
    setFailed(undefined);
    try {
      await apply(draft);
      setDraft(undefined);
    } catch {
      setFailed(draft);
    } finally {
      setPending(false);
    }
  };
  return <>
    <Button size="sm" variant="outline" disabled={locked} onClick={() => { setFailed(undefined); setDraft(position); }}>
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
          <output className="block text-center text-xl font-semibold">{draft != null && label(draft)}</output>
          <input type="range" className="w-full accent-teal-600" aria-label={ja ? '羽根の角度' : 'Slat tilt'}
            aria-valuetext={draft != null ? label(draft) : undefined}
            min={0} max={100} step={1} value={draft ?? 50} disabled={locked}
            onChange={event => setDraft(event.target.valueAsNumber)} />
          <div className="flex justify-between gap-1">
            {[0, 50, 100].map(p => <Button key={p} size="sm" variant={draft === p ? 'default' : 'outline'}
              disabled={locked} onClick={() => setDraft(p)}>{label(p)}</Button>)}
          </div>
        </div>
        {failed != null && failed === draft && position !== failed && <p role="alert">{ja ? '反映を確認できません。現在の状態を確認してください。' : 'Could not confirm the change. Check the current position.'}</p>}
        <AlertDialogFooter>
          <Button variant="outline" disabled={pending} onClick={() => setDraft(undefined)}>{ja ? 'キャンセル' : 'Cancel'}</Button>
          <Button disabled={locked || draft === position} onClick={submit}>
            {pending ? (ja ? '確認中…' : 'Checking…') : (ja ? '適用' : 'Apply')}
          </Button>
        </AlertDialogFooter>
      </AlertDialogContent>
    </AlertDialog>
  </>;
}
