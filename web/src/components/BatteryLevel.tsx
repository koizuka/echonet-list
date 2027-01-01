import { Battery, BatteryLow } from 'lucide-react';
import { getCurrentLocale } from '@/libs/languageHelper';

export function BatteryLevel({ level, label }: { level: number; label?: string }) {
  const ja = getCurrentLocale() === 'ja';
  const low = level <= 20;
  const Icon = low ? BatteryLow : Battery;
  const name = label ?? (ja ? '電池残量' : 'Battery');
  return (
    <div title={name} className={`flex items-center justify-end gap-1 text-xs tabular-nums ${label ? 'pt-1' : 'ml-auto mb-1'} ${low ? 'font-semibold text-destructive' : 'text-muted-foreground'}`}>
      <Icon aria-hidden="true" className="size-4" />
      <span className={label ? undefined : 'sr-only'}>{name}</span>
      <span>{level}%</span>
      {low && <span>{ja ? '残量低下' : 'Low battery'}</span>}
    </div>
  );
}
