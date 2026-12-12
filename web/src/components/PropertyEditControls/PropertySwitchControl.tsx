import { Switch } from '@/components/ui/switch';
import { cn } from '@/libs/utils';
import { PropertyChangeStatus } from './PropertyChangeStatus';

interface PropertySwitchControlProps {
  value: string;
  onChange: (value: string) => void;
  disabled: boolean;
  testId?: string;
  compact?: boolean;
  /** 送信中（確定待ち）。操作をロックしてスピナーを出す */
  pending?: boolean;
  /** 送信中のまま時間がかかっている */
  slow?: boolean;
  /** 失敗したときのメッセージ */
  error?: string | null;
}

export function PropertySwitchControl({
  value,
  onChange,
  disabled,
  testId,
  compact = false,
  pending = false,
  slow = false,
  error = null,
}: PropertySwitchControlProps) {
  return (
    // oxlint-disable-next-line jsx-a11y/click-events-have-key-events, jsx-a11y/no-static-element-interactions
    <div
      className={cn('inline-flex items-center gap-1.5 px-1', compact ? 'py-0' : 'py-2')}
      onClick={(e) => e.stopPropagation()}
    >
      <PropertyChangeStatus pending={pending} slow={slow} error={error} compact={compact} testId={testId} />
      <Switch
        checked={value === 'on'}
        onCheckedChange={(checked) => onChange(checked ? 'on' : 'off')}
        disabled={disabled || pending}
        aria-busy={pending || undefined}
        data-testid={testId}
        className="data-[state=checked]:bg-green-600 data-[state=unchecked]:bg-gray-400 touch-none"
      />
    </div>
  );
}
