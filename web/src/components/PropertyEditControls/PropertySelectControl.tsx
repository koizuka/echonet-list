import { 
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from '@/components/ui/select';
import { getCurrentLocale } from '@/libs/languageHelper';
import type { AliasTranslations } from '@/hooks/types';
import { PropertyChangeStatus } from './PropertyChangeStatus';

const messages = {
  en: { placeholder: 'Select...' },
  ja: { placeholder: '選択...' },
};

interface PropertySelectControlProps {
  value: string;
  currentLabel?: string;
  displaySuffix?: string;
  aliases: Record<string, string>;
  aliasTranslations?: AliasTranslations;
  onChange: (value: string) => void;
  disabled: boolean;
  testId?: string;
  /** 送信中（確定待ち）。操作をロックしてスピナーを出す */
  pending?: boolean;
  /** 送信中のまま時間がかかっている */
  slow?: boolean;
  /** 失敗したときのメッセージ */
  error?: string | null;
}

export function PropertySelectControl({ 
  value,
  currentLabel,
  displaySuffix = '',
  aliases, 
  aliasTranslations,
  onChange, 
  disabled, 
  testId,
  pending = false,
  slow = false,
  error = null,
}: PropertySelectControlProps) {
  const currentLang = getCurrentLocale();
  // Native modes without a writable alias still need a selected Radix item.
  const readOnlyLabel = !value ? currentLabel : undefined;
  const currentItem = '__reported_mode__';
  
  // Function to get display text for an alias
  const getDisplayText = (aliasName: string) => {
    // Use translation if available and not English
    if (aliasTranslations && currentLang !== 'en') {
      const translation = aliasTranslations[aliasName];
      if (translation) {
        return translation;
      }
    }
    
    return aliasName + displaySuffix;
  };
  
  return (
    <div className="inline-flex items-center gap-1.5">
    <Select
      value={readOnlyLabel ? currentItem : value}
      onValueChange={next => {
        if (Object.prototype.hasOwnProperty.call(aliases, next)) onChange(next);
      }}
      disabled={disabled || pending}
    >
      <SelectTrigger className={currentLabel ? "h-7 w-auto min-w-[120px] gap-2" : "h-7 w-[120px]"} data-testid={testId}>
        <SelectValue placeholder={messages[currentLang].placeholder}>
          {value ? getDisplayText(value) : readOnlyLabel}
        </SelectValue>
      </SelectTrigger>
      <SelectContent data-testid={testId ? `${testId}-content` : undefined}>
        {readOnlyLabel && (
          <SelectItem value={currentItem} disabled>{readOnlyLabel}</SelectItem>
        )}
        {Object.keys(aliases).map((aliasName) => (
          <SelectItem key={aliasName} value={aliasName} data-testid={`alias-option-${aliasName}`}>
            {getDisplayText(aliasName)}
          </SelectItem>
        ))}
      </SelectContent>
    </Select>
    <PropertyChangeStatus pending={pending} slow={slow} error={error} testId={testId} />
    </div>
  );
}