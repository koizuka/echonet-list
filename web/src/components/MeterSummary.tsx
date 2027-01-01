import { Droplets, Thermometer } from 'lucide-react';
import type { Device } from '@/hooks/types';
import { getCurrentLocale } from '@/libs/languageHelper';
import { getSensorIconColor } from '@/libs/sensorPropertyHelper';

import { meterReadings } from '@/libs/meter';

export function MeterSummary({ device, devices }: { device: Device; devices: Record<string, Device> }) {
  if (device.isOffline) return <span>{getCurrentLocale() === 'ja' ? 'オフライン' : 'Offline'}</span>;
  return (
    <span className="inline-flex items-center gap-2 text-xs font-medium tabular-nums">
      {meterReadings(device, devices).map(({ code, reading, label, value }) => {
        const Icon = code === '0011' ? Thermometer : Droplets;
        return (
          <span key={code} className="inline-flex items-center gap-1">
            <Icon className={`size-3.5 ${getSensorIconColor(code, 'E0', reading ?? {})}`} />
            <span className="sr-only">{label} </span><span>{value}</span>
          </span>
        );
      })}
    </span>
  );
}
