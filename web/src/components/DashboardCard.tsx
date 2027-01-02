import { TankLevelIcon } from './TankLevelIcon';
import { TriangleAlert, Unplug } from 'lucide-react';
import { Card } from '@/components/ui/card';
import { Tooltip, TooltipContent, TooltipTrigger } from '@/components/ui/tooltip';
import { DeviceIcon } from '@/components/DeviceIcon';
import { PropertySwitchControl } from './PropertyEditControls/PropertySwitchControl';
import { getDashboardStatusProperties } from '@/libs/deviceTypeHelper';
import { edtToHexString, formatPropertyValue, getPropertyDescriptor, isDeviceFaulty, isPropertySettable, shouldShowHexViewer } from '@/libs/propertyHelper';
import { isTemperatureSensor, getTemperatureColor } from '@/libs/sensorPropertyHelper';
import { deviceHasAlias } from '@/libs/deviceIdHelper';
import { cn } from '@/libs/utils';
import type { Device, PropertyDescriptionData, DeviceAlias, PropertyValue } from '@/hooks/types';
import { getCurrentLocale } from '@/libs/languageHelper';
import { usePendingPropertyChange } from '@/hooks/usePendingPropertyChange';

const messages = {
  en: { expand: 'expand', collapse: 'collapse', status: 'Status', noStatus: 'No status data', offline: 'Offline', fault: 'Fault' },
  ja: { expand: '展開', collapse: '折りたたむ', status: '状態', noStatus: '状態データなし', offline: 'オフライン', fault: '異常' },
};

interface StatusItem {
  value: string;
  colorClass: string;
}

function roomHubHumidity(device: Device, devices: Record<string, Device>) {
  const room = device.properties['81']?.string;
  if (!room || ['unspecified', 'undetermined', 'unknown'].includes(room)) return;
  const hubs = Object.values(devices).filter(d =>
    d.isHub2 && !d.isOffline && d.eoj.startsWith('0012:') && d.properties['81']?.string === room);
  if (hubs.length !== 1) return;
  const humidity = hubs[0].properties.E0?.number;
  if (humidity !== undefined && humidity >= 0 && humidity <= 100) return humidity;
}

const shortModes: Record<string, [string, string]> = {
  level1: ['静か', 'Quiet'], level2: ['弱', 'Low'], level3: ['中', 'Med'], level4: ['強', 'High'],
  humidity: ['おまかせ', 'Auto'], sleep: ['睡眠', 'Sleep'],
  drying: ['乾燥', 'Dry'], autoMode: ['のど肌', 'Skin'],
};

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
  const deviceName = aliasInfo.aliasName || device.cloudName || device.name;
  const texts = messages[getCurrentLocale()];
  const cloudNotice = device.cloudName
    ? (getCurrentLocale() === 'ja' ? 'SwitchBot の報告値（通電は未確認）' : 'SwitchBot report · mains power unverified')
    : undefined;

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

  const cloudHumidifier = classCode === '0139' && !!device.cloudName;
  const humidity = cloudHumidifier && !device.isOffline ? roomHubHumidity(device, devices) : undefined;
  const source = humidity === undefined ? '' : (getCurrentLocale() === 'ja' ? '湿度は同室のHub 2' : 'Humidity from Hub 2 in this room');
  if (cloudHumidifier) {
    if (humidity !== undefined) {
      statusItems.push({ value: `${humidity}%`, colorClass: 'text-muted-foreground' });
    }
    const level = device.properties.C1;
    const native = device.properties.F0?.string;
    const mode = native && shortModes[native]
      ? shortModes[native][getCurrentLocale() === 'ja' ? 0 : 1]
      : level?.string
      ? formatPropertyValue(level, getPropertyDescriptor('C1', propertyDescriptions, classCode))
      : undefined;
    if (mode) statusItems.push({ value: mode, colorClass: 'text-muted-foreground' });
  }

  // Determine card styling based on device status
  const isOperational = operationStatus?.string === 'on';
  const isOffline = device.isOffline || false;
  // オフライン中の異常状態は最後に受信した古い値なので、オフライン表示を優先する
  const isFaulty = !isOffline && isDeviceFaulty(device);

  const getFaultText = (): string => {
    const description = device.properties['89'];
    if (!description || description.string === 'no_fault') return texts.fault;
    const descriptor = getPropertyDescriptor('89', propertyDescriptions, classCode);
    // 異常内容は範囲で定義されていて、別名は代表値にしかない。別名がない値はコードをそのまま表示する
    if (shouldShowHexViewer(description, descriptor)) {
      const hex = edtToHexString(description.EDT ?? '')?.replace(/\s/g, '');
      return hex ? `${texts.fault}: 0x${hex}` : texts.fault;
    }
    const value = formatPropertyValue(description, descriptor);
    return value ? `${texts.fault}: ${value}` : texts.fault;
  };
  const alertText = isOffline ? texts.offline : isFaulty ? getFaultText() : null;

  const water = cloudHumidifier && !isOffline ? device.properties.C5?.string : undefined;
  const waterLabel = water
    ? (getCurrentLocale() === 'ja' ? 'タンク水量 ' : 'Tank water level ') +
      formatPropertyValue({ string: water }, getPropertyDescriptor('C5', propertyDescriptions, classCode))
    : undefined;
  // Reserve the same 20px row height for two 12px lines on narrow chips.
  const stackStatus = !!water && statusItems.length > 1;
  const summary = cloudHumidifier && !isOffline ? [source, ...statusItems.map(item => item.value)] : [];
  const buttonName = [deviceName, ...summary, waterLabel, cloudNotice].filter(Boolean).join(', ');

  // 押した瞬間にスイッチを切り替え、確定までロックする
  const powerChange = usePendingPropertyChange(
    operationStatus?.string,
    (value) => onPropertyChange(`${device.ip} ${device.eoj}`, '80', { string: value }),
  );

  return (
    <Card
      className={cn(
        'py-1.5 border transition-all duration-200',
        water ? '@container px-1.5' : 'px-2.5',
        isOffline
          ? 'border-dashed border-amber-500/70 bg-muted/40'
          : isFaulty
            ? 'border-red-500/70'
            : isOperational
              ? 'border-teal-500/50 shadow-sm shadow-teal-500/10'
              : 'border-border/60'
      )}
      data-testid={`dashboard-card-${device.ip}-${device.eoj}`}
    >
      {/* Line 1: Icon + Status + On/Off control */}
      <div className={cn('flex items-center justify-between', water ? 'gap-1' : 'gap-2')}>
        {/* Expandable area: Icon + Status */}
        <Tooltip>
          <TooltipTrigger asChild>
            <button
              type="button"
              className={cn('flex items-center flex-1 min-w-0 cursor-pointer text-left rounded-sm -m-1 p-1 transition-colors hover:bg-accent focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring',
                water ? 'gap-1' : 'gap-2')}
              onClick={onToggleExpand}
              aria-expanded={isExpanded}
              aria-label={`${buttonName}${alertText ? ` (${alertText})` : ''}: ${isExpanded ? texts.collapse : texts.expand}`}
              data-testid={`dashboard-card-expandable-${device.ip}-${device.eoj}`}
            >
              <DeviceIcon device={device} classCode={classCode} className="flex-shrink-0" />
              {isFaulty && (
                <TriangleAlert
                  className="w-3.5 h-3.5 flex-shrink-0 text-red-600 dark:text-red-400"
                  aria-hidden="true"
                  data-testid="dashboard-fault-icon"
                />
              )}
              <span className={cn('text-xs truncate flex-1', stackStatus &&
                '@max-[172px]:flex @max-[172px]:-my-0.5 @max-[172px]:flex-col @max-[172px]:text-[11px] @max-[172px]:leading-3')}>
                {/* オフライン中の値は最後に受信した古い値なので、現在値と誤解されないよう表示しない */}
                {isOffline ? (
                  <span className="inline-flex items-center gap-1 font-medium text-amber-700 dark:text-amber-400">
                    <Unplug className="w-3.5 h-3.5 flex-shrink-0" aria-hidden="true" />
                    <span>{texts.offline}</span>
                  </span>
                ) : device.cloudName && !statusItems.length ? (
                  <span title={cloudNotice}>
                    {deviceName}
                  </span>
                ) : statusItems.length > 0 ? (
                  statusItems.map((item, index) => (
                    <span key={index} className={stackStatus ? '@max-[172px]:truncate' : undefined}>
                      {index > 0 && <span className={cn('text-muted-foreground', stackStatus && '@max-[172px]:hidden')} aria-hidden="true"> / </span>}
                      <span className={item.colorClass} aria-label={`${texts.status}: ${item.value}`}>{item.value}</span>
                    </span>
                  ))
                ) : (
                  <span className="text-muted-foreground" aria-label={texts.noStatus}>---</span>
                )}
              </span>
              {water && <TankLevelIcon level={water} />}
            </button>
          </TooltipTrigger>
          <TooltipContent>
            <p>{deviceName}</p>
            {waterLabel && <p>{waterLabel}</p>}
            {source && <p>{source}</p>}
            {cloudNotice && <p>{cloudNotice}</p>}
            {alertText && <p>{alertText}</p>}
          </TooltipContent>
        </Tooltip>

        {/* オフライン中は on/off が不明なので、off に見えるスイッチは出さない */}
        {!isOffline && isOperationSettable && operationStatus && (
          <PropertySwitchControl
            value={powerChange.displayValue || 'off'}
            onChange={powerChange.change}
            disabled={!isConnected}
            pending={powerChange.isPending}
            slow={powerChange.isSlow}
            error={powerChange.error}
            testId={`dashboard-power-${device.ip}-${device.eoj}`}
            compact
          />
        )}
      </div>

      {/* Line 2: Device name (only when expanded) */}
      {isExpanded && (!device.cloudName || isOffline) && (
        <div className="text-xs text-muted-foreground dark:text-foreground truncate mt-0.5" title={deviceName}>
          {deviceName}
        </div>
      )}
      {isExpanded && isFaulty && (
        <div className="text-xs text-red-600 dark:text-red-400 break-words mt-0.5">
          {alertText}
        </div>
      )}
    </Card>
  );
}
