import { useState } from 'react';
import { getCurrentLocale } from '@/libs/languageHelper';
import type { PendingPropertyChange } from '@/hooks/usePendingPropertyChange';
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from '@/components/ui/select';
import { PropertyChangeStatus } from './PropertyChangeStatus';

const levels = ['level1', 'level2', 'level3', 'level4'];
const modes = ['manual', 'sleep', 'humidity', 'autoMode'];
const labels: Record<string, [string, string]> = {
  manual: ['運転', 'Manual'], sleep: ['おやすみ', 'Sleep'], humidity: ['おまかせ', 'Auto'],
  autoMode: ['のど・肌', 'Throat & skin'], drying: ['乾燥', 'Drying'],
  level1: ['静か', 'Quiet'], level2: ['弱', 'Low'], level3: ['中', 'Medium'], level4: ['強', 'High'],
};

export function EvaporativeModeControl({ change, disabled }: { change: PendingPropertyChange; disabled: boolean }) {
  const ja = getCurrentLocale() === 'ja';
  const label = (key: string) => labels[key]?.[ja ? 0 : 1] ?? key;
  const reported = change.displayValue ?? '';
  const manual = levels.includes(reported);
  const [choosing, setChoosing] = useState(false);
  const locked = disabled || change.isPending;
  const select = (key: string) => {
    setChoosing(key === 'manual' && !manual);
    if (key !== 'manual') change.change(key);
  };
  const mode = manual ? 'manual' : reported;
  return (
    <div className="flex flex-col items-end gap-1">
      <Select value={choosing ? 'manual' : mode} onValueChange={select} disabled={locked}>
        <SelectTrigger aria-label={ja ? '運転モード' : 'Mode'} className="h-7 w-[132px]"><SelectValue /></SelectTrigger>
        <SelectContent>
          {mode && !modes.includes(mode) && <SelectItem value={mode} disabled>{label(mode)}</SelectItem>}
          {modes.map(key => <SelectItem key={key} value={key}>{label(key)}</SelectItem>)}
        </SelectContent>
      </Select>
      {choosing && !manual && <span>{ja ? '現在' : 'Current'}: {label(mode)}</span>}
      {(manual || choosing) && (
        <div className="flex items-center gap-2">
          <span>{ja ? '強さ' : 'Level'}</span>
          <Select value={manual ? reported : ''} onValueChange={select} disabled={locked}>
            <SelectTrigger aria-label={ja ? '強さ' : 'Level'} className="h-7 w-[132px]">
              <SelectValue placeholder={ja ? '強さを選択' : 'Choose level'} />
            </SelectTrigger>
            <SelectContent>
              {levels.map(key => <SelectItem key={key} value={key}>{label(key)}</SelectItem>)}
            </SelectContent>
          </Select>
          {choosing && !manual && <button type="button" onClick={() => setChoosing(false)}>{ja ? '取消' : 'Cancel'}</button>}
        </div>
      )}
      <PropertyChangeStatus pending={change.isPending} slow={change.isSlow} error={change.error} />
    </div>
  );
}
