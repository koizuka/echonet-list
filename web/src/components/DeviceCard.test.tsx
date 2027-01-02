import { describe, it, expect, vi, beforeEach } from 'vitest';
import { render, screen, fireEvent } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { DeviceCard } from './DeviceCard';
import { getCurrentLocale } from '@/libs/languageHelper';
import type { WebSocketConnection } from '@/hooks/useWebSocketConnection';
import type { Device, PropertyDescriptionData } from '@/hooks/types';
import * as deviceIdHelper from '@/libs/deviceIdHelper';

// Mock deviceIdHelper functions
vi.mock('@/libs/deviceIdHelper', () => ({
  deviceHasAlias: vi.fn(() => ({ hasAlias: false, aliasName: undefined, deviceIdentifier: '192.168.1.100 0291:1' })),
  getDeviceIdentifierForAlias: vi.fn(() => '192.168.1.100 0291:1'),
  getDeviceAliases: vi.fn(() => ({ aliases: [], deviceIdentifier: '192.168.1.100 0291:1' }))
}));

// Mock languageHelper to always return 'en' for consistent test behavior
vi.mock('@/libs/languageHelper', () => ({
  getCurrentLocale: vi.fn(() => 'en')
}));

// Mock AliasEditor component
vi.mock('@/components/AliasEditor', () => ({
  AliasEditor: () => <input placeholder="Enter alias name" />
}));

describe('DeviceCard', () => {
  const mockDevice: Device = {
    ip: '192.168.1.100',
    eoj: '0291:1',
    name: 'Single Function Lighting',
    id: undefined,
    lastSeen: new Date().toISOString(),
    properties: {
      '80': { string: 'on' },
      '81': { string: 'living' },
      'B0': { number: 50 },
      '9E': { EDT: btoa(String.fromCharCode(0x02, 0x80, 0xB0)) }
    }
  };

  const mockPropertyDescriptions: Record<string, PropertyDescriptionData> = {
    '': {
      classCode: '',
      properties: {
        '80': { description: 'Operation Status' },
        '81': { description: 'Installation Location' },
        '9E': { description: 'Set Property Map' }
      }
    },
    '0291': {
      classCode: '0291',
      properties: {
        'B0': { description: 'Illuminance Level' }
      }
    }
  };

  const mockOnPropertyChange = vi.fn();
  const mockOnUpdateProperties = vi.fn();
  const mockOnAddAlias = vi.fn();
  const mockOnDeleteAlias = vi.fn();
  const mockGetDeviceClassCode = vi.fn().mockReturnValue('0291');

  beforeEach(() => {
    vi.clearAllMocks();
    // mockReturnValue persists across tests, so reset the locale for each test
    vi.mocked(getCurrentLocale).mockReturnValue('en');
    // Reset mocks to default behavior
    vi.mocked(deviceIdHelper.deviceHasAlias).mockReturnValue({ hasAlias: false, aliasName: undefined, deviceIdentifier: '192.168.1.100 0291:1' });
    vi.mocked(deviceIdHelper.getDeviceAliases).mockReturnValue({ aliases: [], deviceIdentifier: '192.168.1.100 0291:1' });
  });

  it.each([false, true])('orders blind controls and avoids duplicate compact readings (expanded: %s)', expanded => {
    const device = { ...mockDevice, eoj: '0260:7', blindName: 'Window', properties: {
      '9E': { EDT: btoa(String.fromCharCode(2, 0x81, 0xf5)) },
      F0: { string: 'down' }, F1: { number: 72, string: '72%' },
      F2: { number: 98, string: '98%' }, F3: { number: 1, string: '1' },
      F4: { string: 'stopped' }, F5: { number: 36, string: '36' },
    } };
    const descriptions = { '0260': { classCode: '0260', properties: {
      F0: { description: 'Tilt direction' }, F1: { description: 'Slat opening' },
      F2: { description: 'Battery' }, F3: { description: 'Light level' },
      F5: { description: 'Tilt control', numberDesc: { min: 0, max: 100, offset: 0, unit: '', edtLen: 1 } },
    } } };
    render(<DeviceCard device={device} devices={{}} isExpanded={expanded} aliases={{}}
      onToggleExpansion={vi.fn()} propertyDescriptions={descriptions} getDeviceClassCode={d => d.eoj.slice(0, 4)}
      onPropertyChange={mockOnPropertyChange} />);
    expect(screen.getByText('Down 72%')).toBeInTheDocument();
    expect(!!screen.queryByText(/Tilt direction/)).toBe(expanded);
    expect(!!screen.queryByText(/Slat opening/)).toBe(expanded);
    const light = screen.getByText(/Light level/);
    expect(screen.getByRole('slider').compareDocumentPosition(light) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
    expect(light.compareDocumentPosition(screen.getByText(/Battery/)) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
  });

  it('shows an inline blind slider and confirms keyboard and preset changes with Apply', async () => {
    const user = userEvent.setup();
    const device = { ...mockDevice, eoj: '0260:7', blindName: 'Window', properties: {
      '9E': { EDT: btoa(String.fromCharCode(2, 0x81, 0xf5)) },
      F4: { string: 'stopped' }, F5: { number: 36, string: '36' },
    } };
    render(<DeviceCard device={device} devices={{}} isExpanded={false} aliases={{}}
      onToggleExpansion={vi.fn()} propertyDescriptions={{ '0260': { classCode: '0260', properties: {
        F5: { description: 'Tilt control', numberDesc: { min: 0, max: 100, offset: 0, unit: '', edtLen: 1 } },
      } } }} getDeviceClassCode={d => d.eoj.slice(0, 4)}
      onPropertyChange={mockOnPropertyChange} />);
    expect(screen.getByRole('slider')).toBeInTheDocument();
    await user.click(screen.getByRole('button', { name: 'Up closed' }));
    await user.click(screen.getByText('Cancel'));
    expect(mockOnPropertyChange).not.toHaveBeenCalled();
    fireEvent.change(screen.getByRole('slider'), { target: { value: '35' } });
    fireEvent.keyDown(screen.getByRole('slider'), { key: 'Enter' });
    expect(screen.getByText('Down 70%')).toBeInTheDocument();
    expect(mockOnPropertyChange).not.toHaveBeenCalled();
    await user.click(screen.getByText('Apply'));
    expect(mockOnPropertyChange).toHaveBeenCalledExactlyOnceWith(device.ip + ' 0260:7', 'F5', { number: 35 });
    await user.click(screen.getByRole('button', { name: 'Up closed' }));
    expect(mockOnPropertyChange).toHaveBeenCalledTimes(1);
    await user.click(screen.getByText('Apply'));
    expect(mockOnPropertyChange).toHaveBeenNthCalledWith(2, device.ip + ' 0260:7', 'F5', { number: 100 });
  });

  it.each([[0, 15], [20, 7], [21, 1], [100, 0]])('shows blind tilt, %i%% battery and light level %i on a collapsed card', (battery, light) => {
    vi.mocked(getCurrentLocale).mockReturnValue('ja');
    const device = { ...mockDevice, eoj: '0260:7', blindName: 'ブラインドポール', properties: {
      '80': { string: 'on' }, '9E': { EDT: btoa(String.fromCharCode(1, 0x81)) },
      F0: { string: 'down' }, F1: { number: 72, string: '72%' }, F2: { number: battery, string: battery + '%' },
      F3: { number: light, string: String(light) },
    } };
    const descriptions = { '0260': { classCode: '0260', properties: {
      F0: { description: '羽根の向き', aliasTranslations: { down: '下向き' } },
      F1: { description: '開き具合' }, F2: { description: '電池残量' }, F3: { description: '明るさレベル' },
    } } };
    render(<DeviceCard device={device} devices={{}} isExpanded={false} aliases={{}}
      onToggleExpansion={vi.fn()} propertyDescriptions={descriptions} getDeviceClassCode={d => d.eoj.slice(0, 4)}
      onPropertyChange={mockOnPropertyChange} />);
    for (const text of ['ブラインドポール', '下向き', '72%', battery + '%', /明るさレベル/, String(light)]) {
      expect(screen.getByText(text)).toBeInTheDocument();
    }
    expect(screen.getByRole('meter', { name: '明るさレベル' })).toHaveAttribute('value', String(light));
    expect(!!screen.queryByText('残量低下')).toBe(battery <= 20);
    expect(screen.getByText(battery + '%').closest('.border-t')).toHaveClass('py-2');
    const lightValue = screen.getByText(String(light));
    expect(lightValue.compareDocumentPosition(screen.getByText(battery + '%')) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
    expect(screen.queryByRole('switch')).toBeNull();
  });

  it.each([true, false])('shows one native mode selector instead of C1 (expanded: %s)', expanded => {
    const device = { ...mockDevice, eoj: '0139:1', cloudName: 'Room', properties: {
      '80': { string: 'on' }, '9E': { EDT: btoa(String.fromCharCode(2, 0xc1, 0xf0)) },
      C1: {}, F0: { string: 'sleep' },
    } };
    const descriptions = { '0139': { classCode: '0139', properties: {
      F0: { description: 'Mode', aliases: { sleep: 'Bg==' } },
      C1: { description: 'Level', aliases: { high: 'Mw==' } },
    } } };
    render(<DeviceCard device={device} devices={{}} isExpanded={expanded} aliases={{}}
      onToggleExpansion={vi.fn()} propertyDescriptions={descriptions} getDeviceClassCode={d => d.eoj.slice(0, 4)}
      onPropertyChange={mockOnPropertyChange} />);
    expect(screen.getByRole('combobox')).toHaveTextContent('Sleep');
    expect(screen.queryByTestId('alias-select-trigger-C1')).toBeNull();
  });

  it.each([['empty', '空', 0], ['low', '少', 1], ['medium', '中', 2], ['high', '多', 3]] as const)(
    'shows tank level %s once in the footer and highlights only empty', (level, label, bars) => {
      vi.mocked(getCurrentLocale).mockReturnValue('ja');
      const device = { ...mockDevice, eoj: '0139:1', cloudName: 'Room', properties: {
        '80': { string: 'off' }, C5: { string: level },
      } };
      const descriptions = { '0139': { classCode: '0139', properties: {
        C5: { description: 'タンク水量', aliasTranslations: { [level]: label } },
      } } };
      render(<DeviceCard device={device} devices={{}} isExpanded={false} aliases={{}}
        onToggleExpansion={vi.fn()} propertyDescriptions={descriptions} getDeviceClassCode={() => '0139'}
        onPropertyChange={mockOnPropertyChange} />);
      const water = screen.getByText(label);
      expect(water.closest('.border-t')).toHaveClass('py-2');
      expect(water.closest('.border-t')).toContainElement(screen.getByText('タンク水量'));
      expect(water.parentElement?.querySelectorAll('svg rect')).toHaveLength(1 + bars); // Frame and fill bars
      expect(!!water.closest('.text-destructive')).toBe(level === 'empty');
    },
  );

  it.each([true, false])('shows fresh read-only BLE target and water below the mode (expanded: %s)', expanded => {
    vi.mocked(getCurrentLocale).mockReturnValue('ja');
    const descriptions = { '0139': { classCode: '0139', properties: {
      F0: { description: '運転モード', aliases: { sleep: 'Bg==' } },
      C0: { description: '目標湿度' },
      C5: { description: 'タンク水量', aliasTranslations: { low: '少' } },
    } } };
    const card = (mode: string, fresh: boolean) => {
      const device = { ...mockDevice, eoj: '0139:1', cloudName: 'Room', properties: {
        '80': { string: 'on' }, '9E': { EDT: btoa(String.fromCharCode(1, 0xf0)) },
        C0: fresh ? { number: 50, string: '50%' } : {}, C5: fresh ? { string: 'low' } : {}, F0: { string: mode },
      } };
      return <DeviceCard device={device} devices={{}} isExpanded={expanded} aliases={{}}
        onToggleExpansion={vi.fn()} propertyDescriptions={descriptions} getDeviceClassCode={d => d.eoj.slice(0, 4)}
        onPropertyChange={mockOnPropertyChange} />;
    };
    const { rerender } = render(card('sleep', true));
    expect(screen.getByText('50%')).toBeInTheDocument();
    expect(screen.getByText('少')).toBeInTheDocument();
    const mode = screen.getByRole('combobox');
    const target = screen.getByText('50%');
    expect(mode.compareDocumentPosition(target) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
    expect(target.compareDocumentPosition(screen.getByText('少')) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
    rerender(card('', true));
    expect(screen.getByText('50%')).toBeInTheDocument();
    if (expanded) expect(screen.getByText('SwitchBot中継 · クラウドAPI + BLE')).toBeInTheDocument();
    rerender(card('level1', true));
    expect(screen.queryByText('50%')).toBeNull();
    expect(screen.getByText('少')).toBeInTheDocument();
    rerender(card('humidity', false));
    expect(screen.queryByText('50%')).toBeNull();
    expect(screen.queryByText('少')).toBeNull();
  });

  describe('SwitchBot gateway details', () => {
    it.each([
      ['ja', 'SwitchBot中継 · BLE', 'SwitchBot中継 · クラウドAPI'],
      ['en', 'SwitchBot gateway · BLE', 'SwitchBot gateway · Cloud API'],
    ] as const)('shows the transport only in expanded gateway cards (%s)', (lang, ble, cloud) => {
      vi.mocked(getCurrentLocale).mockReturnValue(lang);
      const card = (device: Device, expanded: boolean) => (
        <DeviceCard device={device} devices={{}} isExpanded={expanded} aliases={{}}
          onToggleExpansion={vi.fn()} propertyDescriptions={{}} getDeviceClassCode={d => d.eoj.slice(0, 4)}
          onPropertyChange={mockOnPropertyChange} />
      );
      const meter = { ...mockDevice, eoj: '0011:1', meterName: 'Room', properties: {} };
      const humidifier = { ...mockDevice, eoj: '0139:1', cloudName: 'Humidifier', properties: {} };
      const { rerender } = render(card(meter, false));
      expect(screen.queryByText(ble)).toBeNull();
      rerender(card(meter, true));
      expect(screen.getByText(ble)).toBeInTheDocument();
      const notice = lang === 'ja' ? 'SwitchBot の報告値（通電は未確認）' : 'SwitchBot report · mains power unverified';
      rerender(card(humidifier, false));
      expect(screen.getByTitle(notice)).toContainElement(screen.getByLabelText(notice));
      expect(screen.queryByText(notice)).toBeNull();
      expect(screen.queryByText(cloud)).toBeNull();
      rerender(card(humidifier, true));
      expect(screen.queryByTitle(notice)).toBeNull();
      expect(screen.getByText(notice)).toBeInTheDocument();
      expect(screen.getByText(cloud)).toBeInTheDocument();
      rerender(card({ ...mockDevice, name: 'SwitchBot', eoj: '0139:1' }, true));
      expect(screen.queryByText(cloud)).toBeNull();
      expect(screen.queryByText(notice)).toBeNull();
      expect(screen.queryByText(ble)).toBeNull();
    });
  });

  describe('Compact Mode (collapsed)', () => {
    it('pairs only readings from the same meter in compact mode', () => {
      const temp = { ...mockDevice, meterName: 'Office', eoj: '0011:2', properties: { E0: { string: '23.0℃' } } };
      const humidity = { ...temp, eoj: '0012:2', properties: { E0: { string: '47%' } } };
      render(<DeviceCard device={humidity} devices={{ [`${temp.ip} 0011:2`]: temp }}
        aliases={{}} isExpanded={false} onToggleExpansion={vi.fn()} propertyDescriptions={{}}
        getDeviceClassCode={() => '0012'} onPropertyChange={mockOnPropertyChange} />);
      const temperature = screen.getByText('23.0℃');
      const footer = temperature.closest('.border-t');
      expect(footer).toHaveClass('py-2');
      expect(footer?.firstElementChild).toHaveClass('min-h-5', 'items-center', 'gap-x-3', 'flex-wrap');
      for (const reading of [temperature, screen.getByText('47%')]) {
        expect(footer).toContainElement(reading);
        expect(reading).toHaveClass('text-sm', 'font-medium');
        const row = reading.closest('[title]');
        expect(row).not.toHaveClass('mb-1');
        expect(row?.querySelector('svg')).toHaveClass('h-3', 'w-3');
      }
    });
    it.each([0, 20, 21, 100])('shows one battery per meter at %i%%', level => {
      vi.mocked(getCurrentLocale).mockReturnValue('ja');
      const temp = { ...mockDevice, meterName: 'Office', eoj: '0011:2', properties: {
        E0: { string: '23.0℃' }, F2: { number: level },
      } };
      const humidity = { ...temp, eoj: '0012:2', properties: { ...temp.properties, E0: { string: '47%' } } };
      const card = (device: Device) => <DeviceCard device={device} devices={{ [temp.ip + ' 0011:2']: temp }}
        aliases={{}} isExpanded={false} onToggleExpansion={vi.fn()} propertyDescriptions={{}}
        getDeviceClassCode={() => '0012'} onPropertyChange={mockOnPropertyChange} />;
      const { rerender } = render(card(humidity));
      expect(screen.getByTitle('電池残量')).toHaveTextContent(level + '%');
      expect(!!screen.queryByText('残量低下')).toBe(level <= 20);
      rerender(card({ ...humidity, isHub2: true }));
      expect(screen.queryByTitle('電池残量')).toBeNull();
      rerender(card({ ...humidity, isOffline: true }));
      expect(screen.queryByTitle('電池残量')).toBeNull();
    });

    it('tracks the selected humidity refresh separately', () => {
      const temp = { ...mockDevice, meterName: 'Room', eoj: '0011:1', properties: { E0: { string: '20℃' } } };
      const humidity = { ...temp, eoj: '0012:1', properties: { E0: { string: '45%' } } };
      const key = `${temp.ip} 0012:1`;
      render(<DeviceCard device={temp} devices={{ [key]: humidity }} updatingDevices={new Set([key])}
        aliases={{}} isExpanded onToggleExpansion={vi.fn()} propertyDescriptions={{}} onUpdateProperties={mockOnUpdateProperties}
        getDeviceClassCode={d => d.eoj.slice(0, 4)} onPropertyChange={mockOnPropertyChange} />);
      expect(screen.getByTestId('update-properties-button')).toBeEnabled();
      fireEvent.click(screen.getByRole('button', { name: /Humidity 45%/ }));
      expect(screen.getByTestId('update-properties-button')).toBeDisabled();
    });
    it('does not borrow a reading from another instance', () => {
      const temp = { ...mockDevice, meterName: 'Office', eoj: '0011:3', properties: { E0: { string: '31℃' } } };
      const humidity = { ...temp, eoj: '0012:2', properties: { E0: { string: '47%' } } };
      render(<DeviceCard device={humidity} devices={{ [`${temp.ip} 0011:3`]: temp }}
        aliases={{}} isExpanded={false} onToggleExpansion={vi.fn()} propertyDescriptions={{}}
        getDeviceClassCode={() => '0012'} onPropertyChange={mockOnPropertyChange} />);
      expect(screen.queryByText('31℃')).toBeNull();
      expect(screen.getByText('—')).toBeInTheDocument();
    });
    it('should show only primary properties in compact mode', () => {
      render(
        <DeviceCard
          device={mockDevice}
          isExpanded={false}
          onToggleExpansion={vi.fn()}
          onPropertyChange={mockOnPropertyChange}
          onUpdateProperties={mockOnUpdateProperties}
          propertyDescriptions={mockPropertyDescriptions}
          getDeviceClassCode={mockGetDeviceClassCode}
          devices={{ [`${mockDevice.ip} ${mockDevice.eoj}`]: mockDevice }}
          aliases={{}}
        />
      );

      // Should show primary properties in compact mode
      expect(screen.getByText('Operation Status:')).toBeInTheDocument();
      expect(screen.getByText('Illuminance Level:')).toBeInTheDocument();
      
      // Should NOT show secondary properties or "Other Properties" section in compact mode
      expect(screen.queryByText('Other Properties')).not.toBeInTheDocument();
      expect(screen.queryByText('Installation Location:')).not.toBeInTheDocument();
    });

    it('should use compact styling for property rows', () => {
      render(
        <DeviceCard
          device={mockDevice}
          isExpanded={false}
          onToggleExpansion={vi.fn()}
          onPropertyChange={mockOnPropertyChange}
          onUpdateProperties={mockOnUpdateProperties}
          propertyDescriptions={mockPropertyDescriptions}
          getDeviceClassCode={mockGetDeviceClassCode}
          devices={{ [`${mockDevice.ip} ${mockDevice.eoj}`]: mockDevice }}
          aliases={{}}
        />
      );

      // Check for compact text size by looking for specific property
      const operationStatus = screen.getByText('Operation Status:');
      const container = operationStatus.closest('.text-xs');
      expect(container).toBeInTheDocument();
    });

    it('should not show alias editor in compact mode', () => {
      render(
        <DeviceCard
          device={mockDevice}
          isExpanded={false}
          onToggleExpansion={vi.fn()}
          onPropertyChange={mockOnPropertyChange}
          onUpdateProperties={mockOnUpdateProperties}
          propertyDescriptions={mockPropertyDescriptions}
          getDeviceClassCode={mockGetDeviceClassCode}
          devices={{ [`${mockDevice.ip} ${mockDevice.eoj}`]: mockDevice }}
          aliases={{}}
          onAddAlias={mockOnAddAlias}
          onDeleteAlias={mockOnDeleteAlias}
        />
      );

      // Alias editor should not be present
      expect(screen.queryByPlaceholderText(/alias/i)).not.toBeInTheDocument();
    });

    it('should show device IP and EOJ in compact mode when no alias exists', () => {
      render(
        <DeviceCard
          device={mockDevice}
          isExpanded={false}
          onToggleExpansion={vi.fn()}
          onPropertyChange={mockOnPropertyChange}
          onUpdateProperties={mockOnUpdateProperties}
          propertyDescriptions={mockPropertyDescriptions}
          getDeviceClassCode={mockGetDeviceClassCode}
          devices={{ [`${mockDevice.ip} ${mockDevice.eoj}`]: mockDevice }}
          aliases={{}}
        />
      );

      // IP and EOJ should be visible when no alias exists
      expect(screen.getByText(/192\.168\.1\.100.*0291:1/)).toBeInTheDocument();
    });

    it('should not show device IP and EOJ in compact mode when alias exists', () => {
      // Mock to return that device has alias
      vi.mocked(deviceIdHelper.deviceHasAlias).mockReturnValue({ hasAlias: true, aliasName: 'Living Light', deviceIdentifier: '192.168.1.100 0291:1' });
      
      render(
        <DeviceCard
          device={mockDevice}
          isExpanded={false}
          onToggleExpansion={vi.fn()}
          onPropertyChange={mockOnPropertyChange}
          onUpdateProperties={mockOnUpdateProperties}
          propertyDescriptions={mockPropertyDescriptions}
          getDeviceClassCode={mockGetDeviceClassCode}
          devices={{ [`${mockDevice.ip} ${mockDevice.eoj}`]: mockDevice }}
          aliases={{ 'Living Light': `${mockDevice.ip} ${mockDevice.eoj}` }}
        />
      );

      // IP and EOJ should not be visible when alias exists
      expect(screen.queryByText(/192\.168\.1\.100.*0291:1/)).not.toBeInTheDocument();
    });
  });

  describe('Full Mode (expanded)', () => {
    it('should show all properties in full mode', () => {
      render(
        <DeviceCard
          device={mockDevice}
          isExpanded={true}
          onToggleExpansion={vi.fn()}
          onPropertyChange={mockOnPropertyChange}
          onUpdateProperties={mockOnUpdateProperties}
          propertyDescriptions={mockPropertyDescriptions}
          getDeviceClassCode={mockGetDeviceClassCode}
          devices={{ [`${mockDevice.ip} ${mockDevice.eoj}`]: mockDevice }}
          aliases={{}}
        />
      );

      // Should show properties with their actual rendered names
      expect(screen.getByText('Operation Status:')).toBeInTheDocument();
      expect(screen.getByText('Illuminance Level:')).toBeInTheDocument();
      
      // Should show secondary properties under "Other Properties"
      expect(screen.getByText('Other Properties')).toBeInTheDocument();
      expect(screen.getByText('Installation Location:')).toBeInTheDocument();
    });

    it('should show device IP and EOJ in full mode', () => {
      render(
        <DeviceCard
          device={mockDevice}
          isExpanded={true}
          onToggleExpansion={vi.fn()}
          onPropertyChange={mockOnPropertyChange}
          onUpdateProperties={mockOnUpdateProperties}
          propertyDescriptions={mockPropertyDescriptions}
          getDeviceClassCode={mockGetDeviceClassCode}
          devices={{ [`${mockDevice.ip} ${mockDevice.eoj}`]: mockDevice }}
          aliases={{}}
        />
      );

      // IP and EOJ should be visible
      expect(screen.getByText(/192\.168\.1\.100.*0291:1/)).toBeInTheDocument();
    });

    it('should show alias editor in full mode when props are provided', () => {
      render(
        <DeviceCard
          device={mockDevice}
          isExpanded={true}
          onToggleExpansion={vi.fn()}
          onPropertyChange={mockOnPropertyChange}
          onUpdateProperties={mockOnUpdateProperties}
          propertyDescriptions={mockPropertyDescriptions}
          getDeviceClassCode={mockGetDeviceClassCode}
          devices={{ [`${mockDevice.ip} ${mockDevice.eoj}`]: mockDevice }}
          aliases={{}}
          onAddAlias={mockOnAddAlias}
          onDeleteAlias={mockOnDeleteAlias}
        />
      );

      // Alias editor should be present
      expect(screen.getByPlaceholderText(/Enter alias name/i)).toBeInTheDocument();
    });

    it('should use full styling with more spacing', () => {
      render(
        <DeviceCard
          device={mockDevice}
          isExpanded={true}
          onToggleExpansion={vi.fn()}
          onPropertyChange={mockOnPropertyChange}
          onUpdateProperties={mockOnUpdateProperties}
          propertyDescriptions={mockPropertyDescriptions}
          getDeviceClassCode={mockGetDeviceClassCode}
          devices={{ [`${mockDevice.ip} ${mockDevice.eoj}`]: mockDevice }}
          aliases={{}}
        />
      );

      // Check for full mode spacing by looking for specific property
      expect(screen.getByText('Operation Status:')).toBeInTheDocument();
      // Check that spacing class exists somewhere in the document
      const spacingElements = document.querySelectorAll('.space-y-3');
      expect(spacingElements.length).toBeGreaterThan(0);
    });
  });

  describe('Expand/Collapse Toggle', () => {
    it('should call onToggleExpansion when chevron button is clicked', () => {
      const mockToggle = vi.fn();
      
      render(
        <DeviceCard
          device={mockDevice}
          isExpanded={false}
          onToggleExpansion={mockToggle}
          onPropertyChange={mockOnPropertyChange}
          onUpdateProperties={mockOnUpdateProperties}
          propertyDescriptions={mockPropertyDescriptions}
          getDeviceClassCode={mockGetDeviceClassCode}
          devices={{ [`${mockDevice.ip} ${mockDevice.eoj}`]: mockDevice }}
          aliases={{}}
        />
      );

      const toggleButton = screen.getByTestId('expand-collapse-button');
      fireEvent.click(toggleButton);

      expect(mockToggle).toHaveBeenCalledTimes(1);
    });

    it('should use Japanese labels in a Japanese locale', () => {
      vi.mocked(getCurrentLocale).mockReturnValue('ja');
      const offlineDevice = { ...mockDevice, isOffline: true };
      render(
        <DeviceCard
          device={offlineDevice}
          isExpanded={false}
          onToggleExpansion={vi.fn()}
          onPropertyChange={mockOnPropertyChange}
          onUpdateProperties={mockOnUpdateProperties}
          onDeleteDevice={vi.fn()}
          propertyDescriptions={mockPropertyDescriptions}
          getDeviceClassCode={mockGetDeviceClassCode}
          devices={{ [`${mockDevice.ip} ${mockDevice.eoj}`]: offlineDevice }}
          aliases={{}}
          // History button only renders with a connection; the mounted dialog fetches history
          connection={{ sendMessage: vi.fn().mockResolvedValue({ entries: [] }) } as unknown as WebSocketConnection}
        />
      );
      expect(screen.getByTestId('history-button')).toHaveAttribute('aria-label', '履歴を表示');
      expect(screen.getByTestId('update-properties-button')).toHaveAttribute('aria-label', 'デバイスへの再接続を試す');
      expect(screen.getByTestId('delete-device-button')).toHaveAttribute('aria-label', 'オフラインデバイスを削除');
      expect(screen.getByTestId('expand-collapse-button')).toHaveAttribute('aria-label', 'デバイスの詳細を表示');
    });

    it('should show the last-seen line in Japanese for a Japanese locale', () => {
      vi.mocked(getCurrentLocale).mockReturnValue('ja');
      render(
        <DeviceCard
          device={mockDevice}
          isExpanded={true}
          onToggleExpansion={vi.fn()}
          onPropertyChange={mockOnPropertyChange}
          onUpdateProperties={mockOnUpdateProperties}
          propertyDescriptions={mockPropertyDescriptions}
          getDeviceClassCode={mockGetDeviceClassCode}
          devices={{ [`${mockDevice.ip} ${mockDevice.eoj}`]: mockDevice }}
          aliases={{}}
        />
      );
      expect(screen.getByText(/^最終確認: /)).toBeInTheDocument();
    });

    it('should give the expand/collapse button an accessible name reflecting its state', () => {
      const props = {
        device: mockDevice,
        onToggleExpansion: vi.fn(),
        onPropertyChange: mockOnPropertyChange,
        onUpdateProperties: mockOnUpdateProperties,
        propertyDescriptions: mockPropertyDescriptions,
        getDeviceClassCode: mockGetDeviceClassCode,
        devices: { [`${mockDevice.ip} ${mockDevice.eoj}`]: mockDevice },
        aliases: {},
      };
      const { rerender } = render(<DeviceCard {...props} isExpanded={false} />);
      expect(screen.getByRole('button', { name: 'Expand device details' })).toBeInTheDocument();

      rerender(<DeviceCard {...props} isExpanded={true} />);
      expect(screen.getByRole('button', { name: 'Collapse device details' })).toBeInTheDocument();
    });

    it('should show ChevronDown when collapsed', () => {
      render(
        <DeviceCard
          device={mockDevice}
          isExpanded={false}
          onToggleExpansion={vi.fn()}
          onPropertyChange={mockOnPropertyChange}
          onUpdateProperties={mockOnUpdateProperties}
          propertyDescriptions={mockPropertyDescriptions}
          getDeviceClassCode={mockGetDeviceClassCode}
          devices={{ [`${mockDevice.ip} ${mockDevice.eoj}`]: mockDevice }}
          aliases={{}}
        />
      );

      const toggleButton = screen.getByTestId('expand-collapse-button');
      // ChevronDown has viewBox 0 0 24 24
      expect(toggleButton.querySelector('svg')).toBeInTheDocument();
    });

    it('should show ChevronUp when expanded', () => {
      render(
        <DeviceCard
          device={mockDevice}
          isExpanded={true}
          onToggleExpansion={vi.fn()}
          onPropertyChange={mockOnPropertyChange}
          onUpdateProperties={mockOnUpdateProperties}
          propertyDescriptions={mockPropertyDescriptions}
          getDeviceClassCode={mockGetDeviceClassCode}
          devices={{ [`${mockDevice.ip} ${mockDevice.eoj}`]: mockDevice }}
          aliases={{}}
        />
      );

      const toggleButton = screen.getByTestId('expand-collapse-button');
      // ChevronUp has viewBox 0 0 24 24
      expect(toggleButton.querySelector('svg')).toBeInTheDocument();
    });
  });

  describe('Update Properties Button', () => {
    it('should show refresh button and call handler when clicked', () => {
      render(
        <DeviceCard
          device={mockDevice}
          isExpanded={false}
          onToggleExpansion={vi.fn()}
          onPropertyChange={mockOnPropertyChange}
          onUpdateProperties={mockOnUpdateProperties}
          propertyDescriptions={mockPropertyDescriptions}
          getDeviceClassCode={mockGetDeviceClassCode}
          devices={{ [`${mockDevice.ip} ${mockDevice.eoj}`]: mockDevice }}
          aliases={{}}
          isConnected={true}
        />
      );

      const refreshButton = screen.getByTestId('update-properties-button');
      fireEvent.click(refreshButton);

      expect(mockOnUpdateProperties).toHaveBeenCalledWith('192.168.1.100 0291:1');
    });

    it('should show spinning animation when updating', () => {
      render(
        <DeviceCard
          device={mockDevice}
          isExpanded={false}
          onToggleExpansion={vi.fn()}
          onPropertyChange={mockOnPropertyChange}
          onUpdateProperties={mockOnUpdateProperties}
          propertyDescriptions={mockPropertyDescriptions}
          getDeviceClassCode={mockGetDeviceClassCode}
          devices={{ [`${mockDevice.ip} ${mockDevice.eoj}`]: mockDevice }}
          aliases={{}}
          isUpdating={true}
        />
      );

      const refreshButton = screen.getByTestId('update-properties-button');
      expect(refreshButton).toBeDisabled();
      expect(refreshButton.querySelector('.animate-spin')).toBeInTheDocument();
    });
  });

  describe('Alias Display', () => {
    it('should show alias name instead of device name when alias exists', () => {
      // Mock to return that device has alias
      vi.mocked(deviceIdHelper.deviceHasAlias).mockReturnValue({ hasAlias: true, aliasName: 'Living Light', deviceIdentifier: '192.168.1.100 0291:1' });
      
      const aliasedDevice = { ...mockDevice };
      const devices = { [`${mockDevice.ip} ${mockDevice.eoj}`]: aliasedDevice };
      const aliases = { 'Living Light': `${mockDevice.ip} ${mockDevice.eoj}` };

      render(
        <DeviceCard
          device={aliasedDevice}
          isExpanded={false}
          onToggleExpansion={vi.fn()}
          onPropertyChange={mockOnPropertyChange}
          onUpdateProperties={mockOnUpdateProperties}
          propertyDescriptions={mockPropertyDescriptions}
          getDeviceClassCode={mockGetDeviceClassCode}
          devices={devices}
          aliases={aliases}
        />
      );

      expect(screen.getByTestId('device-title')).toHaveTextContent('Living Light');
    });

    it('should show multiple alias indicator in compact mode', () => {
      // Mock to return multiple aliases
      vi.mocked(deviceIdHelper.getDeviceAliases).mockReturnValue({ 
        aliases: ['Living Light', 'Main Light'],
        deviceIdentifier: '192.168.1.100 0291:1'
      });
      
      const aliasedDevice = { ...mockDevice };
      const devices = { [`${mockDevice.ip} ${mockDevice.eoj}`]: aliasedDevice };
      const aliases = { 
        'Living Light': `${mockDevice.ip} ${mockDevice.eoj}`,
        'Main Light': `${mockDevice.ip} ${mockDevice.eoj}` 
      };

      render(
        <DeviceCard
          device={aliasedDevice}
          isExpanded={false}
          onToggleExpansion={vi.fn()}
          onPropertyChange={mockOnPropertyChange}
          onUpdateProperties={mockOnUpdateProperties}
          propertyDescriptions={mockPropertyDescriptions}
          getDeviceClassCode={mockGetDeviceClassCode}
          devices={devices}
          aliases={aliases}
        />
      );

      // Should show the count badge
      expect(screen.getByText('2')).toBeInTheDocument();
      expect(screen.getByTitle('2 aliases')).toBeInTheDocument();
    });

    it('should show device name beneath alias in expanded mode', () => {
      // Mock to return that device has alias
      vi.mocked(deviceIdHelper.deviceHasAlias).mockReturnValue({ hasAlias: true, aliasName: 'Living Light', deviceIdentifier: '192.168.1.100 0291:1' });
      
      const aliasedDevice = { ...mockDevice };
      const devices = { [`${mockDevice.ip} ${mockDevice.eoj}`]: aliasedDevice };
      const aliases = { 'Living Light': `${mockDevice.ip} ${mockDevice.eoj}` };

      render(
        <DeviceCard
          device={aliasedDevice}
          isExpanded={true}
          onToggleExpansion={vi.fn()}
          onPropertyChange={mockOnPropertyChange}
          onUpdateProperties={mockOnUpdateProperties}
          propertyDescriptions={mockPropertyDescriptions}
          getDeviceClassCode={mockGetDeviceClassCode}
          devices={devices}
          aliases={aliases}
        />
      );

      expect(screen.getByText(/Device:.*Single Function Lighting/)).toBeInTheDocument();
    });
  });

  describe('WebSocket connection state', () => {
    it('should disable update button when disconnected', () => {
      render(
        <DeviceCard
          device={mockDevice}
          isExpanded={false}
          onToggleExpansion={vi.fn()}
          onPropertyChange={mockOnPropertyChange}
          onUpdateProperties={mockOnUpdateProperties}
          propertyDescriptions={mockPropertyDescriptions}
          getDeviceClassCode={mockGetDeviceClassCode}
          devices={{ [`${mockDevice.ip} ${mockDevice.eoj}`]: mockDevice }}
          aliases={{}}
          isConnected={false}
        />
      );

      const updateButton = screen.getByTestId('update-properties-button');
      expect(updateButton).toBeDisabled();
    });

    it('should enable update button when connected', () => {
      render(
        <DeviceCard
          device={mockDevice}
          isExpanded={false}
          onToggleExpansion={vi.fn()}
          onPropertyChange={mockOnPropertyChange}
          onUpdateProperties={mockOnUpdateProperties}
          propertyDescriptions={mockPropertyDescriptions}
          getDeviceClassCode={mockGetDeviceClassCode}
          devices={{ [`${mockDevice.ip} ${mockDevice.eoj}`]: mockDevice }}
          aliases={{}}
          isConnected={true}
        />
      );

      const updateButton = screen.getByTestId('update-properties-button');
      expect(updateButton).not.toBeDisabled();
    });

    it('should default to enabled when isConnected is not specified', () => {
      render(
        <DeviceCard
          device={mockDevice}
          isExpanded={false}
          onToggleExpansion={vi.fn()}
          onPropertyChange={mockOnPropertyChange}
          onUpdateProperties={mockOnUpdateProperties}
          propertyDescriptions={mockPropertyDescriptions}
          getDeviceClassCode={mockGetDeviceClassCode}
          devices={{ [`${mockDevice.ip} ${mockDevice.eoj}`]: mockDevice }}
          aliases={{}}
        />
      );

      const updateButton = screen.getByTestId('update-properties-button');
      expect(updateButton).not.toBeDisabled();
    });
  });

  describe('Last seen timestamp', () => {
    it('should not show last seen in compact mode', () => {
      render(
        <DeviceCard
          device={mockDevice}
          isExpanded={false}
          onToggleExpansion={vi.fn()}
          onPropertyChange={mockOnPropertyChange}
          onUpdateProperties={mockOnUpdateProperties}
          propertyDescriptions={mockPropertyDescriptions}
          getDeviceClassCode={mockGetDeviceClassCode}
          devices={{ [`${mockDevice.ip} ${mockDevice.eoj}`]: mockDevice }}
          aliases={{}}
        />
      );

      // Should not show last seen text in compact mode
      expect(screen.queryByText(/Last seen:/)).not.toBeInTheDocument();
    });

    it('should show last seen in expanded mode', () => {
      render(
        <DeviceCard
          device={mockDevice}
          isExpanded={true}
          onToggleExpansion={vi.fn()}
          onPropertyChange={mockOnPropertyChange}
          onUpdateProperties={mockOnUpdateProperties}
          propertyDescriptions={mockPropertyDescriptions}
          getDeviceClassCode={mockGetDeviceClassCode}
          devices={{ [`${mockDevice.ip} ${mockDevice.eoj}`]: mockDevice }}
          aliases={{}}
        />
      );

      // Should show last seen text in expanded mode
      expect(screen.getByText(/Last seen:/)).toBeInTheDocument();
    });

    it('should show last seen with normal color in expanded mode', () => {
      render(
        <DeviceCard
          device={mockDevice}
          isExpanded={true}
          onToggleExpansion={vi.fn()}
          onPropertyChange={mockOnPropertyChange}
          onUpdateProperties={mockOnUpdateProperties}
          propertyDescriptions={mockPropertyDescriptions}
          getDeviceClassCode={mockGetDeviceClassCode}
          devices={{ [`${mockDevice.ip} ${mockDevice.eoj}`]: mockDevice }}
          aliases={{}}
        />
      );

      const lastSeenText = screen.getByText(/Last seen:/);
      // Check for normal muted color class
      expect(lastSeenText).toHaveClass('text-muted-foreground');
    });
  });

  describe('device deletion', () => {
    it('should show delete button only for offline devices', () => {
      const offlineDevice = { ...mockDevice, isOffline: true };
      const onDeleteDevice = vi.fn();

      render(
        <DeviceCard
          device={offlineDevice}
          isExpanded={false}
          onToggleExpansion={vi.fn()}
          onPropertyChange={vi.fn()}
          propertyDescriptions={{}}
          getDeviceClassCode={() => '0130'}
          devices={{ [`${offlineDevice.ip} ${offlineDevice.eoj}`]: offlineDevice }}
          aliases={{}}
          onDeleteDevice={onDeleteDevice}
        />
      );

      const deleteButton = screen.getByTestId('delete-device-button');
      expect(deleteButton).toBeInTheDocument();
      expect(deleteButton).toHaveAttribute('title', 'Delete offline device');
    });

    it('should not show delete button for online devices', () => {
      const onlineDevice = { ...mockDevice, isOffline: false };

      render(
        <DeviceCard
          device={onlineDevice}
          isExpanded={false}
          onToggleExpansion={vi.fn()}
          onPropertyChange={vi.fn()}
          propertyDescriptions={{}}
          getDeviceClassCode={() => '0130'}
          devices={{ [`${onlineDevice.ip} ${onlineDevice.eoj}`]: onlineDevice }}
          aliases={{}}
          onDeleteDevice={vi.fn()}
        />
      );

      const deleteButton = screen.queryByTestId('delete-device-button');
      expect(deleteButton).not.toBeInTheDocument();
    });

    it('should show confirmation dialog when delete button is clicked', async () => {
      const offlineDevice = { ...mockDevice, isOffline: true };
      const onDeleteDevice = vi.fn();

      render(
        <DeviceCard
          device={offlineDevice}
          isExpanded={false}
          onToggleExpansion={vi.fn()}
          onPropertyChange={vi.fn()}
          propertyDescriptions={{}}
          getDeviceClassCode={() => '0130'}
          devices={{ [`${offlineDevice.ip} ${offlineDevice.eoj}`]: offlineDevice }}
          aliases={{}}
          onDeleteDevice={onDeleteDevice}
        />
      );

      // Click the delete button
      const deleteButton = screen.getByTestId('delete-device-button');
      await userEvent.click(deleteButton);

      // Check if confirmation dialog appears
      expect(screen.getByRole('alertdialog')).toBeInTheDocument();
      expect(screen.getByText('Delete Offline Device')).toBeInTheDocument();
      expect(screen.getByText(/Are you sure you want to delete/)).toBeInTheDocument();
      expect(screen.getByText('Cancel')).toBeInTheDocument();
      expect(screen.getByText('Delete Device')).toBeInTheDocument();
    });

    it('should call onDeleteDevice when confirmed in dialog', async () => {
      const offlineDevice = { ...mockDevice, isOffline: true };
      const onDeleteDevice = vi.fn();

      render(
        <DeviceCard
          device={offlineDevice}
          isExpanded={false}
          onToggleExpansion={vi.fn()}
          onPropertyChange={vi.fn()}
          propertyDescriptions={{}}
          getDeviceClassCode={() => '0130'}
          devices={{ [`${offlineDevice.ip} ${offlineDevice.eoj}`]: offlineDevice }}
          aliases={{}}
          onDeleteDevice={onDeleteDevice}
        />
      );

      // Click the delete button to open dialog
      const deleteButton = screen.getByTestId('delete-device-button');
      await userEvent.click(deleteButton);

      // Click the confirm button in dialog
      const confirmButton = screen.getByText('Delete Device');
      await userEvent.click(confirmButton);

      // Check if onDeleteDevice was called
      expect(onDeleteDevice).toHaveBeenCalledWith('192.168.1.100 0291:1');
    });

    it('should not call onDeleteDevice when cancelled in dialog', async () => {
      const offlineDevice = { ...mockDevice, isOffline: true };
      const onDeleteDevice = vi.fn();

      render(
        <DeviceCard
          device={offlineDevice}
          isExpanded={false}
          onToggleExpansion={vi.fn()}
          onPropertyChange={vi.fn()}
          propertyDescriptions={{}}
          getDeviceClassCode={() => '0130'}
          devices={{ [`${offlineDevice.ip} ${offlineDevice.eoj}`]: offlineDevice }}
          aliases={{}}
          onDeleteDevice={onDeleteDevice}
        />
      );

      // Click the delete button to open dialog
      const deleteButton = screen.getByTestId('delete-device-button');
      await userEvent.click(deleteButton);

      // Click the cancel button in dialog
      const cancelButton = screen.getByText('Cancel');
      await userEvent.click(cancelButton);

      // Check if onDeleteDevice was not called
      expect(onDeleteDevice).not.toHaveBeenCalled();
    });

    it('should disable delete button when device is being deleted', () => {
      const offlineDevice = { ...mockDevice, isOffline: true };

      render(
        <DeviceCard
          device={offlineDevice}
          isExpanded={false}
          onToggleExpansion={vi.fn()}
          onPropertyChange={vi.fn()}
          propertyDescriptions={{}}
          getDeviceClassCode={() => '0130'}
          devices={{ [`${offlineDevice.ip} ${offlineDevice.eoj}`]: offlineDevice }}
          aliases={{}}
          onDeleteDevice={vi.fn()}
          isDeletingDevice={true}
        />
      );

      const deleteButton = screen.getByTestId('delete-device-button');
      expect(deleteButton).toBeDisabled();
    });
  });
});