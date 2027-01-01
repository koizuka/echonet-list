import { BlindControl } from './PropertyEditControls/BlindControl';
import { EvaporativeModeControl } from './PropertyEditControls/EvaporativeModeControl';
import { useState } from 'react';
import { usePendingPropertyChange } from '@/hooks/usePendingPropertyChange';
import { PropertySwitchControl } from './PropertyEditControls/PropertySwitchControl';
import { PropertySelectControl } from './PropertyEditControls/PropertySelectControl';
import { PropertyInputControl } from './PropertyEditControls/PropertyInputControl';
import { PropertySliderControl } from './PropertyEditControls/PropertySliderControl';
import { PropertyDisplay } from './PropertyDisplay';
import { HexViewer } from './HexViewer';
import { getPropertyDescriptor, isPropertySettable, formatPropertyValue, shouldShowHexViewer } from '@/libs/propertyHelper';
import { getCurrentLocale } from '@/libs/languageHelper';
import { shouldUseImmediateSlider } from '@/libs/deviceTypeHelper';
import type { PropertyDescriptor, PropertyValue, Device, PropertyDescriptionData, DeviceAlias } from '@/hooks/types';
import type { LogEntry } from '@/hooks/useLogNotifications';

/**
 * Determines the appropriate control type for a property
 */
type PropertyControlType = 'switch' | 'select' | 'slider' | 'input' | 'display';

/**
 * Gets the appropriate control type for a property based on its characteristics
 */
function getPropertyControlType({
  hasOnOffAliases,
  hasAliases,
  useImmediateSlider,
  hasStringDesc,
  hasNumberDesc,
  isSettable
}: {
  hasOnOffAliases: boolean;
  hasAliases: boolean;
  useImmediateSlider: boolean;
  hasStringDesc: boolean;
  hasNumberDesc: boolean;
  isSettable: boolean;
}): PropertyControlType {
  if (!isSettable && !useImmediateSlider) {
    return 'display';
  }

  // Check for immediate slider first (takes priority)
  if (useImmediateSlider) {
    return 'slider';
  }

  // Switch for properties with exactly on/off aliases
  if (hasOnOffAliases) {
    return 'switch';
  }

  // For numeric properties with both aliases and numberDesc, show both controls
  if (hasNumberDesc && hasAliases && !hasOnOffAliases) {
    return 'select'; // Will also show input control in render logic
  }

  // Select for properties with aliases only (and no number descriptor)
  if (hasAliases && !hasOnOffAliases && !hasNumberDesc) {
    return 'select';
  }

  // Input for properties with string or number descriptors
  if (hasStringDesc || hasNumberDesc) {
    return 'input';
  }

  return 'display';
}

/**
 * Determines if a property is settable based on various conditions
 *
 * @param params - Object containing all the necessary parameters for settability check
 * @returns true if the property can be edited
 */
function determinePropertySettability({
  descriptor,
  hasNumberDesc,
  hasAliases,
  epc,
  device,
  useImmediateSlider,
  isConnected
}: {
  descriptor?: PropertyDescriptor;
  hasNumberDesc: boolean;
  hasAliases: boolean;
  epc: string;
  device: Device;
  useImmediateSlider: boolean;
  isConnected?: boolean;
}): boolean {
  // 1. Property descriptor indicates it's settable (stringSettable, numberDesc, or aliases)
  const hasEditCapability = descriptor?.stringSettable || hasNumberDesc || hasAliases;

  // 2. Property is listed in Set Property Map (EPC 0x9E) OR is an immediate slider property
  const isInSetPropertyMap = isPropertySettable(epc, device);

  // 3. WebSocket connection is active (defaults to connected if not specified)
  const isConnectionActive = isConnected !== false; // Default to true if not specified

  return hasEditCapability && (isInSetPropertyMap || useImmediateSlider) && isConnectionActive;
}

interface PropertyEditorProps {
  device: Device;
  epc: string;
  currentValue: PropertyValue;
  descriptor?: PropertyDescriptor;
  onPropertyChange: (target: string, epc: string, value: PropertyValue) => Promise<void>;
  propertyDescriptions?: Record<string, PropertyDescriptionData>;
  isConnected?: boolean;
  allDevices?: Record<string, Device>;
  aliases?: DeviceAlias;
  getDeviceClassCode?: (device: Device) => string;
  isCompact?: boolean;
  onError?: (error: LogEntry) => void;
}

export function PropertyEditor({
  device,
  epc,
  currentValue,
  descriptor,
  onPropertyChange,
  propertyDescriptions,
  isConnected,
  allDevices,
  aliases,
  getDeviceClassCode,
  isCompact = false,
  onError
}: PropertyEditorProps) {
  
  const deviceId = `${device.ip} ${device.eoj}`;

  const hasAliases = descriptor?.aliases && Object.keys(descriptor.aliases).length > 0;
  const hasNumberDesc = descriptor?.numberDesc;
  const hasStringDesc = descriptor?.stringDesc;
  const currentLang = getCurrentLocale();
  const canShowHexViewer = shouldShowHexViewer(currentValue, descriptor, currentLang);

  // Check if this property should use immediate slider control
  const classCode = device.eoj.split(':')[0];
  // A native mode can explain an empty C1, but is never a writable C1 alias.
  const mode = device.properties.F0?.string;
  let currentLabel: string | undefined;
  if (device.cloudName && classCode === '0139' && epc === 'C1' && !currentValue.string &&
      !device.isOffline && device.properties['80']?.string === 'on' && mode) {
    const native = getPropertyDescriptor('F0', propertyDescriptions ?? {}, classCode, currentLang);
    const label = currentLang === 'ja' ? native?.aliasTranslations?.[mode] ?? mode : mode;
    currentLabel = currentLang === 'ja'
      ? `${label}（${isConnected === false ? '前回取得' : '現在'}）`
      : `${label} (${isConnected === false ? 'last reported' : 'current'})`;
  }
  const useImmediateSlider = hasNumberDesc && shouldUseImmediateSlider(epc, classCode);

  // Check if property is settable
  const isSettable = determinePropertySettability({
    descriptor,
    hasNumberDesc: !!hasNumberDesc,
    hasAliases: !!hasAliases,
    epc,
    device,
    useImmediateSlider: !!useImmediateSlider,
    isConnected
  });

  // For component use, we need these values separately
  const isConnectionActive = isConnected !== false;



  const [isInputEditing, setIsInputEditing] = useState(false);

  // エイリアス選択（スイッチ・セレクト）は押した瞬間に表示を切り替え、確定までロックする
  const targetHumidity = device.cloudName && classCode === '0139' && epc === 'C0';
  const aliasChange = usePendingPropertyChange(
    targetHumidity && currentValue.number != null ? String(currentValue.number) : currentValue.string,
    (aliasName) => onPropertyChange(deviceId, epc, targetHumidity ? { number: Number(aliasName) } : { string: aliasName }),
  );
  const isLoading = aliasChange.isPending;

  // Check if this property has exactly 'on' and 'off' aliases (for switch UI)
  const hasOnOffAliases = hasAliases && descriptor?.aliases &&
    Object.keys(descriptor.aliases).length === 2 &&
    'on' in descriptor.aliases && 'off' in descriptor.aliases;

  // Determine the appropriate control type
  const controlType = getPropertyControlType({
    hasOnOffAliases: !!hasOnOffAliases,
    hasAliases: !!hasAliases,
    useImmediateSlider: !!useImmediateSlider,
    hasStringDesc: !!hasStringDesc,
    hasNumberDesc: !!hasNumberDesc,
    isSettable
  });


  const handleAliasSelect = (aliasName: string) => {
    if (!descriptor?.aliases) return;
    aliasChange.change(aliasName);
  };

  const handleInputSave = async (value: PropertyValue) => {
    await onPropertyChange(deviceId, epc, value);
  };

  // Render appropriate control based on type
  const renderPropertyControl = () => {
    if (device.blindName && classCode === '0260' && epc === 'F5' && isPropertySettable(epc, device)) {
      return <BlindControl name={device.blindName} position={currentValue.number}
        disabled={!isConnectionActive || !!device.isOffline || device.properties.F4?.string !== 'stopped'}
        apply={number => onPropertyChange(deviceId, epc, { number })} />;
    }
    if (device.cloudName && classCode === '0139' && epc === 'F0' && isPropertySettable(epc, device)) {
      const disabled = !isConnectionActive || !!device.isOffline || device.properties['80']?.string !== 'on';
      // Drop an unfinished manual selection if power or connectivity changes.
      return <EvaporativeModeControl key={disabled ? 'locked' : currentValue.string} change={aliasChange} disabled={disabled} />;
    }
    if (targetHumidity && isSettable && currentValue.number != null) {
      const options = Array.from({ length: 31 }, (_, i) => i + 40);
      const value = aliasChange.displayValue ?? '';
      const enabled = !device.isOffline && device.properties['80']?.string === 'on' &&
        (mode === 'humidity' || mode === 'sleep');
      return <PropertySelectControl
        value={options.includes(Number(value)) ? value : ''}
        currentLabel={options.includes(Number(value)) ? undefined : value + '%'}
        aliases={Object.fromEntries(options.map(n => [n, String(n)]))}
        displaySuffix="%"
        disabled={!enabled}
        onChange={aliasChange.change}
        pending={aliasChange.isPending}
        slow={aliasChange.isSlow}
        error={aliasChange.error}
        testId="target-humidity"
      />;
    }
    switch (controlType) {
      case 'display':
        if (currentLabel) return <span>{currentLabel}</span>;
        return (
          <PropertyDisplay
            currentValue={currentValue}
            descriptor={descriptor}
            epc={epc}
            propertyDescriptions={propertyDescriptions}
            device={device}
            allDevices={allDevices}
            aliases={aliases}
            getDeviceClassCode={getDeviceClassCode}
            isCompact={isCompact}
          />
        );

      case 'switch':
        return (
          <PropertySwitchControl
            value={aliasChange.displayValue || 'off'}
            onChange={handleAliasSelect}
            disabled={!isConnectionActive}
            pending={aliasChange.isPending}
            slow={aliasChange.isSlow}
            error={aliasChange.error}
            testId={`operation-status-switch-${epc}`}
          />
        );

      case 'select':
        return (
          <div className="flex items-center gap-2 min-w-0">
            {/* Show alias dropdown only when not editing numeric input */}
            {!isInputEditing && (
              <PropertySelectControl
                currentLabel={currentLabel}
                value={aliasChange.displayValue || ''}
                aliases={descriptor?.aliases || {}}
                aliasTranslations={descriptor?.aliasTranslations}
                onChange={handleAliasSelect}
                disabled={!isConnectionActive}
                pending={aliasChange.isPending}
                slow={aliasChange.isSlow}
                error={aliasChange.error}
                testId={`alias-select-trigger-${epc}`}
              />
            )}
            {/* Show current numeric value when not editing and no string alias is set */}
            {!isInputEditing && !currentValue.string && hasNumberDesc && (
              <span className="text-sm font-medium flex-shrink-0">
                {formatPropertyValue(currentValue, descriptor, currentLang)}
              </span>
            )}
            {/* Show input control for properties with both aliases and numberDesc */}
            {hasNumberDesc && (
              <PropertyInputControl
                currentValue={currentValue}
                descriptor={descriptor}
                onSave={handleInputSave}
                disabled={isLoading || !isConnectionActive}
                testId={epc}
                onEditModeChange={setIsInputEditing}
                hideEditButton={isInputEditing}
              />
            )}
            <HexViewer
              canShowHexViewer={canShowHexViewer}
              currentValue={currentValue}
            />
          </div>
        );

      case 'slider':
        return (
          <div className="relative">
            <div className="flex items-center gap-2">
              <PropertySliderControl
                currentValue={currentValue}
                descriptor={descriptor}
                onSave={handleInputSave}
                disabled={isLoading || !isConnectionActive}
                testId={epc}
                onError={onError}
              />
              <HexViewer
                canShowHexViewer={canShowHexViewer}
                currentValue={currentValue}
              />
            </div>
          </div>
        );

      case 'input':
        return (
          <div className="relative">
            <div className="flex items-center gap-2">
              {!isInputEditing && (
                <span className="text-sm font-medium">
                  {formatPropertyValue(currentValue, descriptor, currentLang)}
                </span>
              )}
              <PropertyInputControl
                currentValue={currentValue}
                descriptor={descriptor}
                onSave={handleInputSave}
                disabled={isLoading || !isConnectionActive}
                testId={epc}
                onEditModeChange={setIsInputEditing}
              />
              <HexViewer
                canShowHexViewer={canShowHexViewer}
                currentValue={currentValue}
              />
            </div>
          </div>
        );

      default:
        return null;
    }
  };

  // For display-only, return the control directly
  if (controlType === 'display') {
    return renderPropertyControl();
  }

  return (
    <div className="flex items-center gap-2">
      {renderPropertyControl()}
    </div>
  );
}