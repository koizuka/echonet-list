import { describe, it, expect, vi, beforeEach } from 'vitest';
import { render, screen, fireEvent, act } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { DashboardCard } from './DashboardCard';
import { TooltipProvider } from '@/components/ui/tooltip';
import type { Device, PropertyDescriptionData } from '@/hooks/types';
import * as deviceIdHelper from '@/libs/deviceIdHelper';
import { getCurrentLocale } from '@/libs/languageHelper';

// Wrapper component for TooltipProvider
const renderWithTooltip = (ui: React.ReactElement) => {
  return render(<TooltipProvider>{ui}</TooltipProvider>);
};

// Mock deviceIdHelper functions
vi.mock('@/libs/deviceIdHelper', () => ({
  deviceHasAlias: vi.fn(() => ({ hasAlias: false, aliasName: undefined, deviceIdentifier: '192.168.1.100 0130:1' })),
  getDeviceIdentifierForAlias: vi.fn(() => '192.168.1.100 0130:1'),
}));

// Mock languageHelper to always return 'en' for consistent test behavior
vi.mock('@/libs/languageHelper', () => ({
  getCurrentLocale: vi.fn(() => 'en')
}));

describe('DashboardCard', () => {
  const createDevice = (overrides: Partial<Device> = {}): Device => ({
    ip: '192.168.1.100',
    eoj: '0130:1',
    name: 'Home Air Conditioner',
    id: undefined,
    lastSeen: new Date().toISOString(),
    properties: {
      '80': { string: 'on' },
      '81': { string: 'living' },
      'BB': { number: 24 },
      'B0': { string: 'cooling' },
      '9E': { EDT: btoa(String.fromCharCode(0x01, 0x80)) } // Set Property Map with EPC 0x80
    },
    ...overrides
  });

  const mockPropertyDescriptions: Record<string, PropertyDescriptionData> = {
    '': {
      classCode: '',
      properties: {
        '80': { description: 'Operation Status' },
        '81': {
          description: 'Installation Location',
          aliases: { living: 'Living Room', kitchen: 'Kitchen' }
        }
      }
    },
    '0130': {
      classCode: '0130',
      properties: {
        'BB': {
          description: 'Room Temperature',
          numberDesc: { min: -50, max: 50, offset: 0, unit: '\u00B0C', edtLen: 1 }
        },
        'B0': {
          description: 'Operation Mode',
          aliases: { cooling: 'Cooling', heating: 'Heating', auto: 'Auto', dry: 'Dry', fan: 'Fan' }
        }
      }
    }
  };

  const mockDevices: Record<string, Device> = {
    '192.168.1.100 0130:1': createDevice()
  };

  const mockOnPropertyChange = vi.fn().mockResolvedValue(undefined);

  beforeEach(() => {
    vi.clearAllMocks();
    // mockReturnValue persists across tests, so reset the locale for each test
    vi.mocked(getCurrentLocale).mockReturnValue('en');
    vi.mocked(deviceIdHelper.deviceHasAlias).mockReturnValue({
      hasAlias: false,
      aliasName: undefined,
      deviceIdentifier: '192.168.1.100 0130:1'
    });
  });

  it.each(['same', 'extraOffline', 'other', 'offline', 'ambiguous', 'meter', 'unspecified'])('uses only a unique room Hub 2 (%s)', scenario => {
    vi.mocked(getCurrentLocale).mockReturnValue('ja');
    const room = scenario === 'unspecified' ? 'unspecified' : 'living2';
    const humidifier = createDevice({ cloudName: 'Mist', eoj: '0139:1' });
    humidifier.properties['81'] = { string: room };
    humidifier.properties.F0 = { string: 'humidity' };
    humidifier.properties.C5 = { string: 'low' };
    const hub = createDevice({ eoj: '0012:1', isHub2: scenario !== 'meter', isOffline: scenario === 'offline',
      properties: { '81': { string: scenario === 'other' ? 'room2' : room }, E0: { number: 42 } } });
    const devices: Record<string, Device> = { hub };
    if (scenario === 'extraOffline') devices.old = { ...hub, eoj: '0012:3', isOffline: true };
    if (scenario === 'ambiguous') devices.second = { ...hub, eoj: '0012:2' };
    renderWithTooltip(<DashboardCard device={humidifier} devices={devices} aliases={{}}
      onPropertyChange={mockOnPropertyChange} propertyDescriptions={mockPropertyDescriptions} />);
    expect(screen.queryByText('42%') !== null).toBe(scenario === 'same' || scenario === 'extraOffline');
    expect(screen.getByText('おまかせ')).toBeInTheDocument();
    expect(screen.getByRole('button', { name: /タンク水量/ })).toBeInTheDocument();
    expect(screen.getByRole('switch')).toBeInTheDocument();
  });

  it.each(['empty', 'low', 'medium', 'high'])('keeps the %s tank visible beside the power switch even when off', level => {
    const device = createDevice({ cloudName: 'Mist', eoj: '0139:1' });
    device.properties['80'] = { string: 'off' };
    device.properties.C5 = { string: level };
    const card = () => <TooltipProvider><DashboardCard device={device} devices={{}} aliases={{}}
      onPropertyChange={mockOnPropertyChange} propertyDescriptions={mockPropertyDescriptions} /></TooltipProvider>;
    const { rerender } = render(card());
    const button = screen.getByRole('button', { name: new RegExp('Tank water level ' + level) });
    const tank = button.querySelector('svg:last-child rect')?.parentElement;
    expect(tank).toBeInTheDocument();
    expect(tank?.classList.contains('text-destructive')).toBe(level === 'empty');
    expect(screen.getByRole('switch')).not.toBeChecked();
    device.isOffline = true;
    rerender(card());
    expect(screen.queryByRole('button', { name: /Tank water level/ })).toBeNull();
    expect(tank).not.toBeInTheDocument();
  });

  it('keeps drying visible with the humidification switch off', () => {
    vi.mocked(getCurrentLocale).mockReturnValue('ja');
    const device = createDevice({ cloudName: 'Mist', eoj: '0139:1' });
    device.properties['80'] = { string: 'off' };
    device.properties.F0 = { string: 'drying' };
    renderWithTooltip(<DashboardCard device={device} devices={{}} aliases={{}}
      onPropertyChange={mockOnPropertyChange} propertyDescriptions={mockPropertyDescriptions} />);
    expect(screen.getByText('乾燥')).toBeInTheDocument();
    expect(screen.getByRole('switch')).not.toBeChecked();
  });

  it('shows the reported strength on a conventional humidifier', () => {
    const device = createDevice({ cloudName: 'Mist', eoj: '0139:1',
      properties: { '80': { string: 'off' }, C1: { string: 'high' } } });
    renderWithTooltip(<DashboardCard device={device} devices={{}} aliases={{}}
      onPropertyChange={mockOnPropertyChange} propertyDescriptions={mockPropertyDescriptions} />);
    expect(screen.getByText('high')).toBeInTheDocument();
    expect(screen.queryByText('Sleep')).toBeNull();
  });

  it.each([true, false])('shows the cloud power switch only with a status (offline: %s)', isOffline => {
    const device = createDevice({ cloudName: 'Study humidifier', eoj: '0139:2', isOffline });
    renderWithTooltip(<DashboardCard device={device} devices={{}} aliases={{}}
      onPropertyChange={mockOnPropertyChange} propertyDescriptions={mockPropertyDescriptions} />);
    if (isOffline) {
      expect(screen.queryByRole('switch')).toBeNull();
      expect(screen.getByText('Offline')).toBeInTheDocument();
    } else {
      expect(screen.getByText('Study humidifier')).toBeInTheDocument();
      expect(screen.getByRole('switch')).toBeInTheDocument();
    }
    expect(screen.getByRole('button', { name: /mains power unverified/ })).toBeInTheDocument();
    expect(mockOnPropertyChange).not.toHaveBeenCalled();
  });

  describe('localization', () => {
    it('should label the expand toggle in Japanese for a Japanese locale', () => {
      vi.mocked(getCurrentLocale).mockReturnValue('ja');
      renderWithTooltip(
        <DashboardCard
          device={createDevice()}
          onPropertyChange={mockOnPropertyChange}
          propertyDescriptions={mockPropertyDescriptions}
          devices={mockDevices}
          aliases={{}}
          isConnected={true}
          isExpanded={false}
          onToggleExpand={vi.fn()}
        />
      );
      const toggle = screen.getByTestId('dashboard-card-expandable-192.168.1.100-0130:1');
      expect(toggle.getAttribute('aria-label')).toMatch(/: 展開$/);
    });
  });

  describe('rendering', () => {
    it('should not render device name by default (collapsed state)', () => {
      renderWithTooltip(
        <DashboardCard
          device={createDevice()}
          onPropertyChange={mockOnPropertyChange}
          propertyDescriptions={mockPropertyDescriptions}
          devices={mockDevices}
          aliases={{}}
          isConnected={true}
          isExpanded={false}
        />
      );

      expect(screen.queryByText('Home Air Conditioner')).not.toBeInTheDocument();
    });

    it('should render device name when expanded', () => {
      renderWithTooltip(
        <DashboardCard
          device={createDevice()}
          onPropertyChange={mockOnPropertyChange}
          propertyDescriptions={mockPropertyDescriptions}
          devices={mockDevices}
          aliases={{}}
          isConnected={true}
          isExpanded={true}
        />
      );

      expect(screen.getByText('Home Air Conditioner')).toBeInTheDocument();
    });

    it('should call onToggleExpand when expandable area is clicked', () => {
      const mockToggle = vi.fn();
      renderWithTooltip(
        <DashboardCard
          device={createDevice()}
          onPropertyChange={mockOnPropertyChange}
          propertyDescriptions={mockPropertyDescriptions}
          devices={mockDevices}
          aliases={{}}
          isConnected={true}
          isExpanded={false}
          onToggleExpand={mockToggle}
        />
      );

      const expandableArea = screen.getByTestId('dashboard-card-expandable-192.168.1.100-0130:1');
      fireEvent.click(expandableArea);

      expect(mockToggle).toHaveBeenCalledTimes(1);
    });

    it('should render the expandable area as a native button', () => {
      renderWithTooltip(
        <DashboardCard
          device={createDevice()}
          onPropertyChange={mockOnPropertyChange}
          propertyDescriptions={mockPropertyDescriptions}
          devices={mockDevices}
          aliases={{}}
          isConnected={true}
          isExpanded={false}
          onToggleExpand={vi.fn()}
        />
      );

      const expandableArea = screen.getByTestId('dashboard-card-expandable-192.168.1.100-0130:1');
      expect(expandableArea.tagName).toBe('BUTTON');
      expect(expandableArea).toHaveAttribute('type', 'button');
      expect(expandableArea).toHaveAttribute('aria-expanded', 'false');
    });

    it('should call onToggleExpand when Enter key is pressed', async () => {
      const mockToggle = vi.fn();
      renderWithTooltip(
        <DashboardCard
          device={createDevice()}
          onPropertyChange={mockOnPropertyChange}
          propertyDescriptions={mockPropertyDescriptions}
          devices={mockDevices}
          aliases={{}}
          isConnected={true}
          isExpanded={false}
          onToggleExpand={mockToggle}
        />
      );

      const expandableArea = screen.getByTestId('dashboard-card-expandable-192.168.1.100-0130:1');
      expandableArea.focus();
      await userEvent.keyboard('{Enter}');

      expect(mockToggle).toHaveBeenCalledTimes(1);
    });

    it('should call onToggleExpand when Space key is pressed', async () => {
      const mockToggle = vi.fn();
      renderWithTooltip(
        <DashboardCard
          device={createDevice()}
          onPropertyChange={mockOnPropertyChange}
          propertyDescriptions={mockPropertyDescriptions}
          devices={mockDevices}
          aliases={{}}
          isConnected={true}
          isExpanded={false}
          onToggleExpand={mockToggle}
        />
      );

      const expandableArea = screen.getByTestId('dashboard-card-expandable-192.168.1.100-0130:1');
      expandableArea.focus();
      await userEvent.keyboard(' ');

      expect(mockToggle).toHaveBeenCalledTimes(1);
    });

    it('should render device name from alias when expanded', () => {
      vi.mocked(deviceIdHelper.deviceHasAlias).mockReturnValue({
        hasAlias: true,
        aliasName: 'Living Room AC',
        deviceIdentifier: '192.168.1.100 0130:1'
      });

      renderWithTooltip(
        <DashboardCard
          device={createDevice()}
          onPropertyChange={mockOnPropertyChange}
          propertyDescriptions={mockPropertyDescriptions}
          devices={mockDevices}
          aliases={{ 'Living Room AC': '192.168.1.100 0130:1' }}
          isConnected={true}
          isExpanded={true}
        />
      );

      expect(screen.getByText('Living Room AC')).toBeInTheDocument();
    });

    it('should render status property values', () => {
      renderWithTooltip(
        <DashboardCard
          device={createDevice()}
          onPropertyChange={mockOnPropertyChange}
          propertyDescriptions={mockPropertyDescriptions}
          devices={mockDevices}
          aliases={{}}
          isConnected={true}
        />
      );

      // Should display temperature and operation mode
      expect(screen.getByText('24°C')).toBeInTheDocument();
      expect(screen.getByText('cooling')).toBeInTheDocument();
    });

    it('should render "---" when status properties are not available', () => {
      const deviceWithoutStatus = createDevice({
        properties: {
          '80': { string: 'on' },
          '81': { string: 'living' },
          '9E': { EDT: btoa(String.fromCharCode(0x01, 0x80)) }
          // No BB or B0 properties
        }
      });

      renderWithTooltip(
        <DashboardCard
          device={deviceWithoutStatus}
          onPropertyChange={mockOnPropertyChange}
          propertyDescriptions={mockPropertyDescriptions}
          devices={mockDevices}
          aliases={{}}
          isConnected={true}
        />
      );

      expect(screen.getByText('---')).toBeInTheDocument();
    });
  });

  describe('on/off switch', () => {
    it('should render switch when operation status is settable', () => {
      renderWithTooltip(
        <DashboardCard
          device={createDevice()}
          onPropertyChange={mockOnPropertyChange}
          propertyDescriptions={mockPropertyDescriptions}
          devices={mockDevices}
          aliases={{}}
          isConnected={true}
        />
      );

      const switchElement = screen.getByRole('switch');
      expect(switchElement).toBeInTheDocument();
    });

    it('should not render switch when operation status is not settable', () => {
      const deviceNotSettable = createDevice({
        properties: {
          '80': { string: 'on' },
          '81': { string: 'living' },
          'BB': { number: 24 },
          '9E': { EDT: btoa(String.fromCharCode(0x00)) } // Empty Set Property Map
        }
      });

      renderWithTooltip(
        <DashboardCard
          device={deviceNotSettable}
          onPropertyChange={mockOnPropertyChange}
          propertyDescriptions={mockPropertyDescriptions}
          devices={mockDevices}
          aliases={{}}
          isConnected={true}
        />
      );

      expect(screen.queryByRole('switch')).not.toBeInTheDocument();
    });

    it('should call onPropertyChange when switch is toggled', async () => {
      renderWithTooltip(
        <DashboardCard
          device={createDevice()}
          onPropertyChange={mockOnPropertyChange}
          propertyDescriptions={mockPropertyDescriptions}
          devices={mockDevices}
          aliases={{}}
          isConnected={true}
        />
      );

      const switchElement = screen.getByRole('switch');
      fireEvent.click(switchElement);

      expect(mockOnPropertyChange).toHaveBeenCalledWith(
        '192.168.1.100 0130:1',
        '80',
        { string: 'off' }
      );
    });

    it('moves the switch immediately, locks it while pending, and reverts on failure', async () => {
      let rejectChange: (e: Error) => void = () => {};
      const onChange = vi.fn(() => new Promise<void>((_resolve, reject) => { rejectChange = reject; }));
      renderWithTooltip(
        <DashboardCard
          device={createDevice()}
          onPropertyChange={onChange}
          propertyDescriptions={mockPropertyDescriptions}
          devices={mockDevices}
          aliases={{}}
          isConnected={true}
        />
      );

      const switchElement = screen.getByRole('switch');
      fireEvent.click(switchElement);
      expect(switchElement).toHaveAttribute('aria-checked', 'false');
      expect(switchElement).toBeDisabled();

      await act(async () => { rejectChange(new Error('timed out')); });
      expect(switchElement).toHaveAttribute('aria-checked', 'true');
      expect(switchElement).not.toBeDisabled();
      expect(screen.getByTestId('dashboard-power-192.168.1.100-0130:1-error')).toBeInTheDocument();
    });

    it('should disable switch when not connected', () => {
      renderWithTooltip(
        <DashboardCard
          device={createDevice()}
          onPropertyChange={mockOnPropertyChange}
          propertyDescriptions={mockPropertyDescriptions}
          devices={mockDevices}
          aliases={{}}
          isConnected={false}
        />
      );

      const switchElement = screen.getByRole('switch');
      expect(switchElement).toBeDisabled();
    });

    it('should not call onToggleExpand when switch is clicked', () => {
      const mockToggle = vi.fn();
      renderWithTooltip(
        <DashboardCard
          device={createDevice()}
          onPropertyChange={mockOnPropertyChange}
          propertyDescriptions={mockPropertyDescriptions}
          devices={mockDevices}
          aliases={{}}
          isConnected={true}
          isExpanded={false}
          onToggleExpand={mockToggle}
        />
      );

      // Click the switch
      const switchElement = screen.getByRole('switch');
      fireEvent.click(switchElement);

      // onToggleExpand should not have been called
      expect(mockToggle).not.toHaveBeenCalled();
    });
  });

  describe('styling', () => {
    it('should have green border when device is operational (on)', () => {
      renderWithTooltip(
        <DashboardCard
          device={createDevice()}
          onPropertyChange={mockOnPropertyChange}
          propertyDescriptions={mockPropertyDescriptions}
          devices={mockDevices}
          aliases={{}}
          isConnected={true}
        />
      );

      const card = screen.getByTestId('dashboard-card-192.168.1.100-0130:1');
      expect(card).toHaveClass('border-teal-500/50');
    });

    it('should not have teal border when device is off', () => {
      const offDevice = createDevice({
        properties: {
          '80': { string: 'off' },
          '81': { string: 'living' },
          'BB': { number: 24 },
          '9E': { EDT: btoa(String.fromCharCode(0x01, 0x80)) }
        }
      });

      renderWithTooltip(
        <DashboardCard
          device={offDevice}
          onPropertyChange={mockOnPropertyChange}
          propertyDescriptions={mockPropertyDescriptions}
          devices={mockDevices}
          aliases={{}}
          isConnected={true}
        />
      );

      const card = screen.getByTestId('dashboard-card-192.168.1.100-0130:1');
      expect(card).not.toHaveClass('border-teal-500/50');
    });
  });

  describe('offline and fault status', () => {
    const cardId = 'dashboard-card-192.168.1.100-0130:1';
    const toggleId = 'dashboard-card-expandable-192.168.1.100-0130:1';
    const renderCard = (overrides: Partial<Device>, isExpanded = false) => renderWithTooltip(
      <DashboardCard
        device={createDevice(overrides)}
        onPropertyChange={mockOnPropertyChange}
        propertyDescriptions={mockPropertyDescriptions}
        devices={mockDevices}
        aliases={{}}
        isConnected={true}
        isExpanded={isExpanded}
      />
    );
    const faultProperties = (extra: Device['properties'] = {}): Device['properties'] => ({
      ...createDevice().properties,
      '88': { string: 'fault' },
      ...extra,
    });

    it('shows an offline label instead of the switch and the stale values', () => {
      renderCard({ isOffline: true });
      expect(screen.getByText('Offline')).toBeInTheDocument();
      expect(screen.queryByRole('switch')).not.toBeInTheDocument();
      expect(screen.queryByText(/24/)).not.toBeInTheDocument();
    });

    it('does not use the operational border for an offline device last seen on', () => {
      renderCard({ isOffline: true });
      expect(screen.getByTestId(cardId)).toHaveClass('border-dashed');
      expect(screen.getByTestId(cardId)).not.toHaveClass('border-teal-500/50');
    });

    it('localizes the offline label and includes it in the accessible name', () => {
      vi.mocked(getCurrentLocale).mockReturnValue('ja');
      renderCard({ isOffline: true });
      expect(screen.getByText('オフライン')).toBeInTheDocument();
      expect(screen.getByTestId(toggleId)).toHaveAccessibleName(/オフライン/);
    });

    it('marks a faulty device while keeping its values and switch', () => {
      renderCard({ properties: faultProperties() });
      expect(screen.getByTestId(cardId)).toHaveClass('border-red-500/70');
      expect(screen.getByTestId(toggleId)).toHaveAccessibleName(/Fault/);
      expect(screen.getByTestId('dashboard-fault-icon')).toBeInTheDocument();
      expect(screen.getByText(/24/)).toBeInTheDocument();
      expect(screen.getByRole('switch')).toBeEnabled();
    });

    it('shows the fault description when expanded', () => {
      renderCard({ properties: faultProperties({ '89': { string: 'repair_sensor_malfunction' } }) }, true);
      expect(screen.getByText('Fault: repair_sensor_malfunction')).toBeInTheDocument();
    });

    it('shows the raw code for a fault description without an alias', () => {
      // 0x001F is within the sensor malfunction range, but only 0x001E has an alias
      renderCard({ properties: faultProperties({ '89': { EDT: btoa(String.fromCharCode(0x00, 0x1f)) } }) }, true);
      expect(screen.getByText('Fault: 0x001F')).toBeInTheDocument();
    });

    it('omits a fault description that says no_fault', () => {
      renderCard({ properties: faultProperties({ '89': { string: 'no_fault' } }) }, true);
      expect(screen.getByText('Fault')).toBeInTheDocument();
    });

    it('prefers offline over a stale fault', () => {
      renderCard({ isOffline: true, properties: faultProperties() });
      expect(screen.getByText('Offline')).toBeInTheDocument();
      expect(screen.queryByTestId('dashboard-fault-icon')).not.toBeInTheDocument();
    });

    it('shows neither indicator for a healthy device', () => {
      renderCard({ properties: { ...createDevice().properties, '88': { string: 'no_fault' } } });
      expect(screen.queryByText('Offline')).not.toBeInTheDocument();
      expect(screen.queryByTestId('dashboard-fault-icon')).not.toBeInTheDocument();
    });
  });
});
