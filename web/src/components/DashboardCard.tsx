import { Card } from '@/components/ui/card';
import { Tooltip, TooltipContent, TooltipTrigger } from '@/components/ui/tooltip';
import { DeviceIcon } from '@/components/DeviceIcon';
import { PropertySwitchControl } from './PropertyEditControls/PropertySwitchControl';
import { getDashboardStatusProperties } from '@/libs/deviceTypeHelper';
import { formatPropertyValue, getPropertyDescriptor, isPropertySettable } from '@/libs/propertyHelper';
import { isTemperatureSensor, getTemperatureColor } from '@/libs/sensorPropertyHelper';
import { deviceHasAlias } from '@/libs/deviceIdHelper';
import { cn } from '@/libs/utils';
import type { Device, PropertyDescriptionData, DeviceAlias, PropertyValue } from '@/hooks/types';
import { getCurrentLocale } from '@/libs/languageHelper';
import { usePendingPropertyChange } from '@/hooks/usePendingPropertyChange';

const messages = {
  en: { expand: 'expand', collapse: 'collapse', status: 'Status', noStatus: 'No status data' },
  ja: { expand: '展開', collapse: '折りたたむ', status: '状態', noStatus: '状態データなし' },
};

interface StatusItem {
  value: string;
  colorClass: string;
}

interface DashboardCardProps {
  device: Device;
  onPropertyChange: (target: string, epc: string, value: { string: string }) => Promise<void>;
  propertyDescriptions: Record<string, PropertyDescriptionData>;
  devices: Record<string, Device>;
  aliases: DeviceAlias;
  isConnected?: boolean;
  isExpanded?: boolean;
  onToggleExpand?: () => void;
}

export function DashboardCard({
  device,
  onPropertyChange,
  propertyDescriptions,
  devices,
  aliases,
  isConnected = true,
  isExpanded = false,
  onToggleExpand
}: DashboardCardProps) {
  const classCode = device.eoj.split(':')[0];
  const aliasInfo = deviceHasAlias(device, devices, aliases);
  const deviceName = aliasInfo.aliasName || device.name;
  const texts = messages[getCurrentLocale()];

  // Get operation status for on/off control
  const operationStatus = device.properties['80'];
  const isOperationSettable = isPropertySettable('80', device);

  // Get dashboard status properties and format their values with colors
  const statusEpcs = getDashboardStatusProperties(classCode) || [];
  const getStatusColorClass = (epc: string, property: PropertyValue): string => {
    if (isTemperatureSensor(classCode, epc) && property.number !== undefined) {
      return getTemperatureColor(property.number);
    }
    return 'text-muted-foreground';
  };

  const statusItems: StatusItem[] = statusEpcs
    .map(epc => {
      const property = device.properties[epc];
      if (!property) return null;
      const descriptor = getPropertyDescriptor(epc, propertyDescriptions, classCode);
      const value = formatPropertyValue(property, descriptor);
      if (!value) return null;
      return {
        value,
        colorClass: getStatusColorClass(epc, property)
      };
    })
    .filter((v): v is StatusItem => v !== null);

  // Determine card styling based on device status
  const isOperational = operationStatus?.string === 'on';
  const isOffline = device.isOffline || false;

  // 押した瞬間にスイッチを切り替え、確定までロックする
  const powerChange = usePendingPropertyChange(
    operationStatus?.string,
    (value) => onPropertyChange(`${device.ip} ${device.eoj}`, '80', { string: value }),
  );

  return (
    <Card
      className={cn(
        'py-1.5 px-2.5 border transition-all duration-200',
        isOffline && 'opacity-50',
        isOperational
          ? 'border-teal-500/50 shadow-sm shadow-teal-500/10'
          : 'border-border/60'
      )}
      data-testid={`dashboard-card-${device.ip}-${device.eoj}`}
    >
      {/* Line 1: Icon + Status + On/Off control */}
      <div className="flex items-center justify-between gap-2">
        {/* Expandable area: Icon + Status */}
        <Tooltip>
          <TooltipTrigger asChild>
            <button
              type="button"
              className="flex items-center gap-2 flex-1 min-w-0 cursor-pointer text-left rounded-sm -m-1 p-1 transition-colors hover:bg-accent focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring"
              onClick={onToggleExpand}
              aria-expanded={isExpanded}
              aria-label={`${deviceName}: ${isExpanded ? texts.collapse : texts.expand}`}
              data-testid={`dashboard-card-expandable-${device.ip}-${device.eoj}`}
            >
              <DeviceIcon device={device} classCode={classCode} className="flex-shrink-0" />
              <span className="text-xs truncate flex-1">
                {statusItems.length > 0 ? (
                  statusItems.map((item, index) => (
                    <span key={index}>
                      {index > 0 && <span className="text-muted-foreground" aria-hidden="true"> / </span>}
                      <span className={item.colorClass} aria-label={`${texts.status}: ${item.value}`}>{item.value}</span>
                    </span>
                  ))
                ) : (
                  <span className="text-muted-foreground" aria-label={texts.noStatus}>---</span>
                )}
              </span>
            </button>
          </TooltipTrigger>
          <TooltipContent>
            <p>{deviceName}</p>
          </TooltipContent>
        </Tooltip>

        {isOperationSettable && operationStatus && (
          <PropertySwitchControl
            value={powerChange.displayValue || 'off'}
            onChange={powerChange.change}
            disabled={!isConnected || isOffline}
            pending={powerChange.isPending}
            slow={powerChange.isSlow}
            error={powerChange.error}
            testId={`dashboard-power-${device.ip}-${device.eoj}`}
            compact
          />
        )}
      </div>

      {/* Line 2: Device name (only when expanded) */}
      {isExpanded && (
        <div className="text-xs text-muted-foreground dark:text-foreground truncate mt-0.5" title={deviceName}>
          {deviceName}
        </div>
      )}
    </Card>
  );
}
