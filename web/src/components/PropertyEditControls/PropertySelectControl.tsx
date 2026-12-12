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
  
  // Function to get display text for an alias
  const getDisplayText = (aliasName: string) => {
    // Use translation if available and not English
    if (aliasTranslations && currentLang !== 'en') {
      const translation = aliasTranslations[aliasName];
      if (translation) {
        return translation;
      }
    }
    
    return aliasName;
  };
  
  return (
    <div className="inline-flex items-center gap-1.5">
    <Select
      value={value || ''}
      onValueChange={onChange}
      disabled={disabled || pending}
    >
      <SelectTrigger className="h-7 w-[120px]" data-testid={testId}>
        {/* Radix renders `placeholder` (not children) while the value is empty */}
        <SelectValue placeholder={messages[currentLang].placeholder}>
          {value ? getDisplayText(value) : null}
        </SelectValue>
      </SelectTrigger>
      <SelectContent data-testid={testId ? `${testId}-content` : undefined}>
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