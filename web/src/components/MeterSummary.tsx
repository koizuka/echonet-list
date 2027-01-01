import { Droplets, Thermometer } from 'lucide-react';
import type { Device } from '@/hooks/types';
import { getCurrentLocale } from '@/libs/languageHelper';
import { getSensorIconColor } from '@/libs/sensorPropertyHelper';

export function meterLabel(device: Device) {
  if (!device.meterName) return device.name;
  const temp = device.eoj.startsWith('0011:');
  return getCurrentLocale() === 'ja'
    ? `${device.meterName}（${temp ? '温度' : '湿度'}）`
    : `${device.meterName} (${temp ? 'Temperature' : 'Humidity'})`;
}

export function MeterSummary({ device, devices }: { device: Device; devices: Record<string, Device> }) {
  const instance = device.eoj.split(':')[1];
  if (device.isOffline) return <span>{getCurrentLocale() === 'ja' ? 'オフライン' : 'Offline'}</span>;
  return (
    <span className="inline-flex items-center gap-2 text-xs font-medium tabular-nums">
      {['0011', '0012'].map(code => {
        const eoj = `${code}:${instance}`;
        const sensor = eoj === device.eoj ? device : devices[`${device.ip} ${eoj}`];
        const reading = sensor?.meterName && !sensor.isOffline ? sensor.properties.E0 : undefined;
        const Icon = code === '0011' ? Thermometer : Droplets;
        return (
          <span key={code} className="inline-flex items-center gap-1">
            <Icon className={`size-3.5 ${getSensorIconColor(code, 'E0', reading ?? {})}`} />
            {reading?.string || '—'}
          </span>
        );
      })}
    </span>
  );
}
