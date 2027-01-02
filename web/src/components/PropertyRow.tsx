import { BatteryLevel } from './BatteryLevel';
import { Sun } from 'lucide-react';
import { PropertyEditor } from './PropertyEditor';
import { PropertyDisplay } from './PropertyDisplay';
import { formatPropertyValue, getPropertyName, getPropertyDescriptor, isPropertySettable } from '@/libs/propertyHelper';
import { isSensorProperty, SENSOR_PROPERTY_ICONS, getSensorIconColor } from '@/libs/sensorPropertyHelper';
import { getCurrentLocale } from '@/libs/languageHelper';
import type { Device, PropertyValue, PropertyDescriptionData, DeviceAlias } from '@/hooks/types';

interface PropertyRowProps {
  device: Device;
  epc: string;
  value: PropertyValue;
  isCompact: boolean;
  sensorLabel?: string;
  onPropertyChange: (target: string, epc: string, value: PropertyValue) => Promise<void>;
  propertyDescriptions: Record<string, PropertyDescriptionData>;
  classCode: string;
  isConnected?: boolean;
  allDevices?: Record<string, Device>;
  aliases?: DeviceAlias;
  getDeviceClassCode?: (device: Device) => string;
}

export function PropertyRow({
  device,
  epc,
  value,
  isCompact,
  sensorLabel,
  onPropertyChange,
  propertyDescriptions,
  classCode,
  isConnected,
  allDevices,
  aliases,
  getDeviceClassCode
}: PropertyRowProps) {
  
  const currentLang = getCurrentLocale();
  const propertyName = getPropertyName(epc, propertyDescriptions, classCode, currentLang);
  const propertyDescriptor = getPropertyDescriptor(epc, propertyDescriptions, classCode, currentLang);
  
  // Check if property is settable
  const hasEditCapability = propertyDescriptor?.stringSettable || 
    propertyDescriptor?.numberDesc || 
    (propertyDescriptor?.aliases && Object.keys(propertyDescriptor.aliases).length > 0);
  const isInSetPropertyMap = propertyDescriptor && isPropertySettable(epc, device);
  const isSettable = hasEditCapability && isInSetPropertyMap;

  // Check if this is a sensor property for special compact display
  const isSensor = isSensorProperty(classCode, epc);
  const sensorKey = `${classCode}:${epc}`;
  const SensorIconComponent = SENSOR_PROPERTY_ICONS[sensorKey];
  const sensorIconColor = getSensorIconColor(classCode, epc, value);

  if (isCompact && device.cloudName && classCode === '0139' && epc === 'C5' && !isSettable) {
    const empty = value.string === 'empty';
    const bars = ['empty', 'low', 'medium', 'high'].indexOf(value.string ?? '');
    return (
      <div className={`ml-auto mb-1 flex items-center gap-1 text-xs ${empty ? 'font-semibold text-destructive' : 'text-muted-foreground'}`}>
        {bars >= 0 && (
          <svg aria-hidden="true" className="size-4" viewBox="0 0 16 16" fill="none">
            <rect x="2.5" y="1.5" width="11" height="13" rx="2" stroke="currentColor" />
            {[0, 1, 2].slice(0, bars).map(i => (
              <rect key={i} x="4.5" y={10.5 - i * 3.5} width="7" height="2" rx="0.5" fill="currentColor" />
            ))}
          </svg>
        )}
        <span>{propertyName}</span>
        <span>{formatPropertyValue(value, propertyDescriptor, currentLang)}</span>
      </div>
    );
  }

  if (device.blindName && classCode === '0260' && epc === 'F5' && isSettable) {
    return <PropertyEditor device={device} epc={epc} currentValue={value} descriptor={propertyDescriptor}
      onPropertyChange={onPropertyChange} isConnected={isConnected} isCompact={isCompact} />;
  }

  if (isCompact && device.blindName && classCode === '0260' && value.number != null) {
    const level = value.number;
    if (epc === 'F3') {
      return (
        <div className="flex items-center gap-2 py-1 text-xs font-medium">
          <Sun aria-hidden="true" className="size-4 shrink-0 text-amber-600 dark:text-amber-400" />
          <span>{propertyName}</span>
          <meter className="sr-only" aria-label={propertyName} min={0} max={15} value={level} />
          <div aria-hidden="true" className="flex min-w-12 flex-1 gap-0.5">
            {Array.from({ length: 15 }, (_, i) => (
              <span key={i} className={`h-2 flex-1 rounded-sm ${i < level ? 'bg-amber-500' : 'bg-muted-foreground/20'}`} />
            ))}
          </div>
          <span className="text-sm font-semibold tabular-nums">{level}</span>
        </div>
      );
    }
    if (epc === 'F2') {
      return <BatteryLevel level={level} label={propertyName} />;
    }
  }

  if (isCompact && isSensor && SensorIconComponent) {
    // Sensor properties in compact mode: icon + value only
    return (
      <div className="inline-flex items-center gap-1 text-xs mr-3 mb-1" title={sensorLabel ?? propertyName}>
        {sensorLabel && <span className="sr-only">{sensorLabel} </span>}
        <SensorIconComponent className={`h-3 w-3 ${sensorIconColor}`} />
        <div>
          {isSettable ? (
            <PropertyEditor
              device={device}
              epc={epc}
              currentValue={value}
              descriptor={propertyDescriptor}
              onPropertyChange={onPropertyChange}
              propertyDescriptions={propertyDescriptions}
              isConnected={isConnected}
              allDevices={allDevices}
              aliases={aliases}
              getDeviceClassCode={getDeviceClassCode}
              isCompact={isCompact}
            />
          ) : (
            <PropertyDisplay
              currentValue={value}
              descriptor={propertyDescriptor}
              epc={epc}
              propertyDescriptions={propertyDescriptions}
              device={device}
              allDevices={allDevices}
              aliases={aliases}
              getDeviceClassCode={getDeviceClassCode}
              isCompact={isCompact}
            />
          )}
        </div>
      </div>
    );
  }

  if (isCompact) {
    // Non-sensor properties in compact mode: traditional label + value display
    return (
      <div className="text-xs relative">
        <div className="flex flex-wrap items-center gap-x-2 gap-y-1">
          <span className="font-medium text-muted-foreground">
            {propertyName}:
          </span>
          <div className="ml-auto">
            {isSettable ? (
              <PropertyEditor
                device={device}
                epc={epc}
                currentValue={value}
                descriptor={propertyDescriptor}
                onPropertyChange={onPropertyChange}
                propertyDescriptions={propertyDescriptions}
                isConnected={isConnected}
                allDevices={allDevices}
                aliases={aliases}
                getDeviceClassCode={getDeviceClassCode}
                isCompact={isCompact}
              />
            ) : (
              <PropertyDisplay
                currentValue={value}
                descriptor={propertyDescriptor}
                epc={epc}
                propertyDescriptions={propertyDescriptions}
                device={device}
                allDevices={allDevices}
                aliases={aliases}
                getDeviceClassCode={getDeviceClassCode}
                isCompact={isCompact}
              />
            )}
          </div>
        </div>
      </div>
    );
  }

  return (
    <div className="space-y-1 relative">
      <div className="flex flex-wrap items-start gap-x-2 gap-y-1">
        <span className="text-sm font-medium text-muted-foreground">
          {propertyName}:
        </span>
        <div className="ml-auto">
          <PropertyEditor
            device={device}
            epc={epc}
            currentValue={value}
            descriptor={propertyDescriptor}
            onPropertyChange={onPropertyChange}
            propertyDescriptions={propertyDescriptions}
            isConnected={isConnected}
            allDevices={allDevices}
            aliases={aliases}
            getDeviceClassCode={getDeviceClassCode}
            isCompact={isCompact}
          />
        </div>
      </div>
    </div>
  );
}