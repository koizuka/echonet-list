import type { Device } from '@/hooks/types';
import { getCurrentLocale } from './languageHelper';

function key(device: Device, code: string) {
  return `${device.ip} ${code}:${device.eoj.split(':')[1]}`;
}

// Only collapse pairs present in this tab. Groups can contain a single sensor.
export function meterCards(devices: Device[]) {
  const keys = new Set(devices.filter(d => d.meterName).map(d => `${d.ip} ${d.eoj}`));
  return devices.filter(d => !d.meterName || !d.eoj.startsWith('0012:') || !keys.has(key(d, '0011')));
}

export function meterReadings(device: Device, devices: Record<string, Device>) {
  const ja = getCurrentLocale() === 'ja';
  return ['0011', '0012'].map(code => {
    const candidate = device.eoj.startsWith(code + ':') ? device : devices[key(device, code)];
    const sensor = candidate?.meterName ? candidate : undefined;
    const reading = sensor && !sensor.isOffline ? sensor.properties.E0 : undefined;
    const label = code === '0011' ? (ja ? '温度' : 'Temperature') : (ja ? '湿度' : 'Humidity');
    return { code, sensor, reading, label, value: reading?.string || '—' };
  });
}
