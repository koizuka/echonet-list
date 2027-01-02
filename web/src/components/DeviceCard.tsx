import { BatteryLevel } from './BatteryLevel';
import { ChevronDown, ChevronUp, RefreshCw, Trash2, History, Bluetooth, Cloud } from 'lucide-react';
import { Card, CardContent, CardHeader, CardTitle } from '@/components/ui/card';
import { Badge } from '@/components/ui/badge';
import { Button } from '@/components/ui/button';
import { PropertyRow } from '@/components/PropertyRow';
import { AliasEditor } from '@/components/AliasEditor';
import { DeviceDeleteConfirmDialog } from '@/components/DeviceDeleteConfirmDialog';
import { DeviceHistoryDialog } from '@/components/DeviceHistoryDialog';
import { meterReadings } from '@/libs/meter';
import { DeviceIcon } from '@/components/DeviceIcon';
import { useState } from 'react';
import { isPropertyPrimary, getSortedPrimaryProperties, shouldShowPropertyInCompactMode } from '@/libs/deviceTypeHelper';
import { deviceHasAlias, getDeviceIdentifierForAlias, getDeviceAliases } from '@/libs/deviceIdHelper';
import { isSensorProperty } from '@/libs/sensorPropertyHelper';
import { getPropertyDescriptor, isPropertySettable, isDeviceOperational, isDeviceFaulty, isOperationStatusSettable } from '@/libs/propertyHelper';
import type { Device, PropertyValue, PropertyDescriptionData } from '@/hooks/types';
import type { WebSocketConnection } from '@/hooks/useWebSocketConnection';
import { getCurrentLocale } from '@/libs/languageHelper';

const messages = {
  en: {
    offline: 'Offline',
    history: 'View device history',
    updating: 'Updating...',
    reconnect: 'Try to reconnect device',
    update: 'Update device properties',
    deleteOffline: 'Delete offline device',
    expand: 'Expand device details',
    collapse: 'Collapse device details',
    otherProperties: 'Other Properties',
    aliasCount: (n: number) => `${n} aliases`,
    device: 'Device',
    lastSeen: 'Last seen',
    switchBotBLE: 'SwitchBot gateway · BLE',
    cloudNotice: 'SwitchBot report · mains power unverified',
    switchBotCloud: 'SwitchBot gateway · Cloud API',
  },
  ja: {
    offline: 'オフライン',
    history: '履歴を表示',
    updating: '更新中...',
    reconnect: 'デバイスへの再接続を試す',
    update: 'プロパティを更新',
    deleteOffline: 'オフラインデバイスを削除',
    expand: 'デバイスの詳細を表示',
    collapse: 'デバイスの詳細を閉じる',
    otherProperties: 'その他のプロパティ',
    aliasCount: (n: number) => `${n}個のエイリアス`,
    device: 'デバイス',
    lastSeen: '最終確認',
    switchBotBLE: 'SwitchBot中継 · BLE',
    cloudNotice: 'SwitchBot の報告値（通電は未確認）',
    switchBotCloud: 'SwitchBot中継 · クラウドAPI',
  },
};

interface DeviceCardProps {
  device: Device;
  isExpanded: boolean;
  onToggleExpansion: () => void;
  onPropertyChange: (target: string, epc: string, value: PropertyValue) => Promise<void>;
  onUpdateProperties?: (target: string) => Promise<void>;
  isUpdating?: boolean;
  updatingDevices?: ReadonlySet<string>;
  propertyDescriptions: Record<string, PropertyDescriptionData>;
  getDeviceClassCode: (device: Device) => string;
  devices: Record<string, Device>;
  aliases: Record<string, string>;
  onAddAlias?: (alias: string, target: string) => Promise<void>;
  onDeleteAlias?: (alias: string) => Promise<void>;
  isAliasLoading?: boolean;
  isConnected?: boolean;
  onDeleteDevice?: (target: string) => Promise<void>;
  isDeletingDevice?: boolean;
  connection?: WebSocketConnection;
  serverStartupTime?: Date | null;
}

export function DeviceCard({
  device: primary,
  isExpanded,
  onToggleExpansion,
  onPropertyChange,
  onUpdateProperties,
  isUpdating: updatingPrimary = false,
  updatingDevices,
  propertyDescriptions,
  getDeviceClassCode,
  devices,
  aliases,
  onAddAlias,
  onDeleteAlias,
  isAliasLoading = false,
  isConnected = true,
  onDeleteDevice,
  isDeletingDevice = false,
  connection,
  serverStartupTime,
}: DeviceCardProps) {
  const [selected, setSelected] = useState(primary.eoj);
  const readings = primary.meterName ? meterReadings(primary, devices) : [];
  const device = (isExpanded && readings.find(r => r.sensor?.eoj === selected)?.sensor) || primary;
  const isUpdating = updatingDevices?.has(`${device.ip} ${device.eoj}`) ?? updatingPrimary;
  const [isDeleteDialogOpen, setIsDeleteDialogOpen] = useState(false);
  const [isHistoryDialogOpen, setIsHistoryDialogOpen] = useState(false);
  const aliasInfo = deviceHasAlias(device, devices, aliases);
  const deviceAliasesInfo = getDeviceAliases(device, devices, aliases);
  const classCode = getDeviceClassCode(device);
  const deviceIdentifier = getDeviceIdentifierForAlias(device, devices);

  // Device status for styling
  const isOperational = isDeviceOperational(device);
  const isFaulty = isDeviceFaulty(device);
  const isOffline = device.isOffline || false;
  const isControllable = isOperationStatusSettable(device);
  const texts = messages[getCurrentLocale()];
  const updateButtonLabel = isUpdating
    ? texts.updating
    : device.isOffline ? texts.reconnect : texts.update;

  // Determine border color based on device status
  const getBorderColorClass = (): string => {
    if (isOffline) {
      return 'border-muted-foreground/30';
    }
    if (isFaulty) {
      return 'border-red-500/60 glow-error';
    }
    if (isOperational && isControllable) {
      return 'border-teal-500/60 glow-on';
    }
    return 'border-border'; // Default border
  };

  // Get primary properties in sorted order (Operation Status first)
  const nativeMode = device.cloudName && classCode === '0139' && device.properties.F0?.string && isPropertySettable('F0', device);
  const compactBlindSlider = !isExpanded && device.blindName && classCode === '0260' &&
    device.properties.F5?.number != null && isPropertySettable('F5', device) &&
    getPropertyDescriptor('F5', propertyDescriptions, classCode, getCurrentLocale())?.numberDesc;
  const primaryProps = getSortedPrimaryProperties(device).filter(([epc, value]) => {
    if (compactBlindSlider && (epc === 'F0' || epc === 'F1')) return false;
    if (device.blindName) return epc !== '80' && (epc !== 'F1' || value.number != null);
    if (!device.cloudName) return true;
    if (epc === 'C1') return !nativeMode;
    if (epc === 'C0') {
      const mode = device.properties.F0?.string;
      return value.number != null && (!mode || mode === 'sleep' || mode === 'humidity');
    }
    if (epc === 'C5') return !!value.string;
    return epc !== 'B4' || !!value.EDT || value.number != null;
  });
  if (nativeMode) primaryProps.splice(primaryProps[0]?.[0] === '80' ? 1 : 0, 0, ['F0', device.properties.F0]);
  const hasBLE = primaryProps.some(([epc]) => epc === 'C0' || epc === 'C5');
  const canEdit = (epc: string) => isConnected && !device.isOffline &&
    !(device.cloudName && (epc === 'C1' || epc === 'F0') && device.properties['80']?.string !== 'on');
  const secondaryProps = Object.entries(device.properties).filter(([epc, value]) =>
    !(device.cloudName && epc === 'F0' && (nativeMode || !value.string)) &&
    !isPropertyPrimary(epc, classCode)
  );

  // For compact view, separate sensor and non-sensor properties
  const inFooter = (epc: string) => isSensorProperty(classCode, epc) ||
    (classCode === '0139' && !!device.cloudName && epc === 'C5');
  const primarySensorProps = primaryProps.filter(([epc]) => inFooter(epc));
  const primaryNonSensorProps = primaryProps.filter(([epc]) => !inFooter(epc));


  return (
    <Card 
      className={`transition-all duration-200 w-full max-w-sm flex flex-col relative border-2 ${getBorderColorClass()} ${device.isOffline ? 'after:absolute after:inset-0 after:bg-background/60 after:pointer-events-none after:rounded-lg' : ''}`} 
      data-testid={`device-card-${device.ip}-${device.eoj}`}
    >
      <CardHeader className="pb-2 px-3 pt-3">
        <div className="flex items-start justify-between gap-2">
          <div className="space-y-1 flex-1 min-w-0">
            <div className="flex items-center gap-2">
              <DeviceIcon device={device} classCode={classCode} />
              <CardTitle className="text-sm font-semibold truncate" data-testid="device-title">
                {aliasInfo.aliasName || device.meterName || device.blindName || device.cloudName || device.name}
              </CardTitle>
              {!isExpanded && device.cloudName && (
                <span title={texts.cloudNotice} className="shrink-0 text-muted-foreground">
                  <Cloud aria-label={texts.cloudNotice} className="size-3.5" />
                </span>
              )}
              {/* Multiple alias indicator in compact mode */}
              {!isExpanded && deviceAliasesInfo.aliases.length > 1 && (
                <div className="inline-flex items-center justify-center w-4 h-4 text-xs font-bold text-primary-foreground bg-primary rounded-full" title={texts.aliasCount(deviceAliasesInfo.aliases.length)}>
                  {deviceAliasesInfo.aliases.length}
                </div>
              )}
            </div>
            {aliasInfo.hasAlias && isExpanded && (
              <p className="text-xs text-muted-foreground truncate">
                {texts.device}: {device.name}
              </p>
            )}
            {(isExpanded || !aliasInfo.hasAlias) && (
              <p className="text-xs text-muted-foreground">
                {device.ip} - {device.eoj}
              </p>
            )}
          </div>
          <div className="flex items-center gap-1 shrink-0 relative z-10">
            {connection && (
              <Button
                variant="ghost"
                size="sm"
                onClick={() => setIsHistoryDialogOpen(true)}
                className="h-6 w-6 p-0"
                aria-label={texts.history}
                title={texts.history}
                disabled={!isConnected}
                data-testid="history-button"
              >
                <History className="h-3 w-3" />
              </Button>
            )}
            {onUpdateProperties && (
              <Button
                variant="ghost"
                size="sm"
                onClick={() => onUpdateProperties(`${device.ip} ${device.eoj}`)}
                className="h-6 w-6 p-0"
                aria-label={updateButtonLabel}
                title={updateButtonLabel}
                disabled={isUpdating || !isConnected}
                data-testid="update-properties-button"
              >
                <RefreshCw className={`h-3 w-3 ${isUpdating ? 'animate-spin' : ''}`} />
              </Button>
            )}
            {device.isOffline && !device.meterName && !device.blindName && !device.cloudName && onDeleteDevice && (
              <>
                <Button
                  variant="ghost"
                  size="sm"
                  className="h-6 w-6 p-0 text-destructive hover:text-destructive hover:bg-destructive/10"
                  aria-label={texts.deleteOffline}
                  title={texts.deleteOffline}
                  disabled={isDeletingDevice || !isConnected}
                  data-testid="delete-device-button"
                  onClick={() => setIsDeleteDialogOpen(true)}
                >
                  <Trash2 className="h-3 w-3" />
                </Button>
                <DeviceDeleteConfirmDialog
                  device={device}
                  aliasName={aliasInfo.aliasName}
                  onDeleteDevice={onDeleteDevice}
                  isDeletingDevice={isDeletingDevice}
                  isConnected={isConnected}
                  isOpen={isDeleteDialogOpen}
                  onOpenChange={setIsDeleteDialogOpen}
                />
              </>
            )}
            <Button
              variant="ghost"
              size="sm"
              onClick={onToggleExpansion}
              className="h-6 w-6 p-0"
              aria-label={isExpanded ? texts.collapse : texts.expand}
              aria-expanded={isExpanded}
              data-testid="expand-collapse-button"
            >
              {isExpanded ? (
                <ChevronUp className="h-3 w-3" />
              ) : (
                <ChevronDown className="h-3 w-3" />
              )}
            </Button>
          </div>
        </div>
        {isExpanded && (device.meterName || device.blindName || device.cloudName) && (
          <Badge variant="secondary" className="self-start gap-1 font-medium">
            {device.blindName && isPropertySettable('F5', device) ? (
              <><Cloud className="size-3.5" aria-hidden="true" />{texts.switchBotCloud} + BLE</>
            ) : device.meterName || device.blindName ? (
              <><Bluetooth className="size-3.5" aria-hidden="true" />{texts.switchBotBLE}</>
            ) : (
              <><Cloud className="size-3.5" aria-hidden="true" />{texts.switchBotCloud}{hasBLE && ' + BLE'}</>
            )}
          </Badge>
        )}
        {isExpanded && device.cloudName && (
          <p className="text-xs text-muted-foreground">{texts.cloudNotice}</p>
        )}
      </CardHeader>
      
      {/* Alias Editor - Full width below header */}
      {isExpanded && readings.length > 0 && (
        <div className="flex gap-1 px-3 pb-2">
          {readings.map(({ sensor, label, value }) => sensor && (
            <Button key={sensor.eoj} size="sm" variant={device.eoj === sensor.eoj ? 'secondary' : 'ghost'}
              aria-pressed={device.eoj === sensor.eoj} onClick={() => setSelected(sensor.eoj)}>
              {label} {value}
            </Button>
          ))}
        </div>
      )}
      {isExpanded && onAddAlias && onDeleteAlias && deviceIdentifier && (
        <div className="px-3 pb-2">
          <AliasEditor
            device={device}
            aliases={deviceAliasesInfo.aliases}
            onAddAlias={onAddAlias}
            onDeleteAlias={onDeleteAlias}
            isLoading={isAliasLoading}
            deviceIdentifier={deviceIdentifier}
            isConnected={isConnected}
          />
        </div>
      )}
      
      <CardContent className="pt-0 px-3 pb-0 flex flex-col flex-1">
        {/* Main content area that grows to fill space */}
        <div className="flex-1">
          {/* Show primary properties */}
          {primaryProps.length > 0 && (
            <div className={`${isExpanded ? 'space-y-3' : 'space-y-0.5'} ${!isExpanded ? 'mb-2' : 'mb-3'}`}>
              {isExpanded ? (
                // Expanded mode: show all properties as separate rows
                primaryProps.map(([epc, value]) => (
                  <PropertyRow 
                    key={epc} 
                    device={device}
                    epc={epc} 
                    value={value} 
                    isCompact={false}
                    onPropertyChange={onPropertyChange}
                    propertyDescriptions={propertyDescriptions}
                    classCode={classCode}
                    isConnected={canEdit(epc)}
                    allDevices={devices}
                    aliases={aliases}
                    getDeviceClassCode={getDeviceClassCode}
                  />
                ))
              ) : (
                // Compact mode: show only non-sensor properties here, filtered by visibility conditions
                primaryNonSensorProps
                  .filter(([epc]) => shouldShowPropertyInCompactMode(epc, device, classCode))
                  .map(([epc, value]) => (
                    <PropertyRow
                      key={epc}
                      device={device}
                      epc={epc}
                      value={value}
                      isCompact={true}
                      onPropertyChange={onPropertyChange}
                      propertyDescriptions={propertyDescriptions}
                      classCode={classCode}
                      isConnected={canEdit(epc)}
                      allDevices={devices}
                      aliases={aliases}
                      getDeviceClassCode={getDeviceClassCode}
                    />
                  ))
              )}
            </div>
          )}

          {/* Show secondary properties only when expanded */}
          {isExpanded && secondaryProps.length > 0 && (
            <div className="border-t pt-2">
              <h4 className="text-xs font-medium mb-2 text-muted-foreground">
                {texts.otherProperties}
              </h4>
              <div className="space-y-3">
                {secondaryProps.map(([epc, value]) => (
                  <PropertyRow 
                    key={epc} 
                    device={device}
                    epc={epc} 
                    value={value}
                    isCompact={false}
                    onPropertyChange={onPropertyChange}
                    propertyDescriptions={propertyDescriptions}
                    classCode={classCode}
                    isConnected={isConnected && (!device.isOffline || (!!(device.meterName || device.blindName || device.cloudName) && epc === '81'))}
                    allDevices={devices}
                    aliases={aliases}
                    getDeviceClassCode={getDeviceClassCode}
                  />
                ))}
              </div>
            </div>
          )}

        </div>

        {/* Sensor properties in compact mode - positioned at the bottom */}
        {!isExpanded && (device.meterName || primarySensorProps.length > 0) && (
          <div className="border-t pt-2 mt-2">
            <div className="flex flex-wrap items-center">
              {device.meterName ? (
                device.isOffline ? (
                  <span className="mb-1 text-sm font-medium">{texts.offline}</span>
                ) : readings.map(({ code, sensor, reading, label, value }) => (
                  <PropertyRow
                    key={code}
                    device={sensor ?? device}
                    epc="E0"
                    value={reading ?? { string: value }}
                    isCompact
                    sensorLabel={label}
                    onPropertyChange={onPropertyChange}
                    propertyDescriptions={propertyDescriptions}
                    classCode={code}
                    isConnected={isConnected}
                  />
                ))
              ) : primarySensorProps
                .filter(([epc]) => shouldShowPropertyInCompactMode(epc, device, classCode))
                .map(([epc, value]) => (
                  <PropertyRow
                    key={epc}
                    device={device}
                    epc={epc}
                    value={value}
                    isCompact={true}
                    onPropertyChange={onPropertyChange}
                    propertyDescriptions={propertyDescriptions}
                    classCode={classCode}
                    isConnected={isConnected}
                    allDevices={devices}
                    aliases={aliases}
                    getDeviceClassCode={getDeviceClassCode}
                  />
                ))}
              {device.meterName && !device.isHub2 && !device.isOffline && device.properties.F2?.number != null && (
                <BatteryLevel level={device.properties.F2.number} />
              )}
            </div>
          </div>
        )}

        {/* Last seen timestamp - only show in expanded mode */}
        {isExpanded && (
          <div className="border-t pt-2 pb-3 mt-2">
            <p className="text-xs text-muted-foreground">
              {texts.lastSeen}: {new Date(device.lastSeen).toLocaleString()}
            </p>
          </div>
        )}
      </CardContent>

      {/* Device History Dialog */}
      {connection && (
        <DeviceHistoryDialog
          device={device}
          connection={connection}
          isOpen={isHistoryDialogOpen}
          onOpenChange={setIsHistoryDialogOpen}
          propertyDescriptions={propertyDescriptions}
          classCode={classCode}
          isConnected={isConnected}
          aliases={aliases}
          allDevices={devices}
          serverStartupTime={serverStartupTime}
        />
      )}
    </Card>
  );
}