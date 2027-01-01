import { commandErrorMessage } from '@/libs/commandError';
import { usePropertyDescriptions } from '@/hooks/usePropertyDescriptions';
import { getAllTabs, getDevicesForTab as getDevicesForTabHelper, hasAnyOperationalDevice, hasAnyFaultyDevice, translateLocationId, getTabDisplayName, getTabsWithSeparators } from '@/libs/locationHelper';
import { deviceHasAlias } from '@/libs/deviceIdHelper';
import { getCurrentLocale } from '@/libs/languageHelper';
import { getUnusedGroupName } from '@/libs/groupHelper';
import { getPropertyName, formatPropertyValue, getPropertyDescriptor } from '@/libs/propertyHelper';
import { generateLogEntryId } from '@/libs/idHelper';
import { cn } from '@/libs/utils';
import { useCardExpansion } from '@/hooks/useCardExpansion';
import { usePersistedTab } from '@/hooks/usePersistedTab';
import { useAutoReconnect } from '@/hooks/useAutoReconnect';
import { meterCards } from '@/libs/meter';
import { DeviceCard } from '@/components/DeviceCard';
import { DashboardTabContent } from '@/components/DashboardTabContent';
import { useLogNotifications } from '@/hooks/useLogNotifications';
import { NotificationBell } from '@/components/NotificationBell';
import { GroupNameEditor } from '@/components/GroupNameEditor';
import { GroupMemberEditor } from '@/components/GroupMemberEditor';
import { GroupManagementPanel } from '@/components/GroupManagementPanel';
import { RefreshAllOfflineButton } from '@/components/RefreshAllOfflineButton';
import { ConnectionStatusBadge } from '@/components/ConnectionStatusBadge';
import { Card, CardContent } from '@/components/ui/card';
import { Button } from '@/components/ui/button';
import { Tabs, TabsContent, TabsList, TabsTrigger } from '@/components/ui/tabs';
import { Plus, Settings } from 'lucide-react';
import { useState, useEffect, useMemo, useRef, useCallback, Suspense, lazy } from 'react';

// Lazy load heavy dialog to reduce initial bundle size.
// Libraries used only by a lazy-loaded component must be excluded from the
// `vendor` chunk group in vite.config.ts, or they are loaded eagerly anyway.
const LocationSettingsDialog = lazy(() =>
  import('@/components/LocationSettingsDialog').then(m => ({ default: m.LocationSettingsDialog }))
);
import type { PropertyValue } from '@/hooks/types';
import type { LogEntry } from '@/hooks/useLogNotifications';

// Error message templates with placeholders
const ERROR_MESSAGE_TEMPLATES = {
  property_change: {
    en: 'Failed to change {propertyName} of {deviceName} to {value}',
    ja: '{deviceName} の {propertyName} を {value} に変更できませんでした'
  },
  update_properties: {
    en: 'Failed to update properties of {deviceName}',
    ja: '{deviceName} のプロパティ更新に失敗しました'
  },
  update_all_offline: {
    en: 'Failed to update all offline devices',
    ja: 'すべてのオフラインデバイスの更新に失敗しました'
  },
  delete_device: {
    en: 'Failed to delete {deviceName}',
    ja: '{deviceName} の削除に失敗しました'
  },
  add_alias: {
    en: 'Failed to add alias "{alias}" to {deviceName}',
    ja: '{deviceName} にエイリアス「{alias}」を追加できませんでした'
  },
  delete_alias: {
    en: 'Failed to delete alias "{alias}"',
    ja: 'エイリアス「{alias}」の削除に失敗しました'
  }
} as const;

// Type for error operations
type ErrorOperation = keyof typeof ERROR_MESSAGE_TEMPLATES;

const APP_MESSAGES = {
  en: {
    powerOn: 'Power status: at least one device is ON',
    powerOff: 'Power status: all devices are OFF or there are no devices',
    fault: 'At least one device has a fault',
    noDevicesDiscover: 'No devices found. Click refresh to discover devices.',
    noInitialState: 'Initial data has not been received from the server',
    cannotConnect: (state: string) => `Cannot connect to the server (${state})`,
    // Accessible names must contain the visible text (WCAG 2.5.3)
    locationSettings: 'Location settings',
    location: 'Location',
    newGroup: 'New group',
    // Default name for a new group tab; group names cannot contain whitespace
    newGroupTabName: '@new-group',
    noDevices: 'No devices found.',
    noDevicesInGroup: (group: string) => `No devices found in group ${group}.`,
    noDevicesIn: (location: string) => `No devices found in ${location}.`,
  },
  ja: {
    powerOn: '電源状態: 1 台以上がオン',
    powerOff: '電源状態: すべてオフ、またはデバイスなし',
    fault: '異常のあるデバイスがあります',
    noDevicesDiscover: 'デバイスが見つかりません。更新してデバイスを探索してください。',
    noInitialState: 'サーバーから初期情報が受信できていません',
    cannotConnect: (state: string) => `サーバーに接続できません (${state})`,
    locationSettings: '設置場所の設定',
    location: '設置場所',
    newGroup: '新規グループ',
    newGroupTabName: '@新規グループ',
    noDevices: 'デバイスが見つかりません。',
    noDevicesInGroup: (group: string) => `グループ ${group} にデバイスがありません。`,
    noDevicesIn: (location: string) => `${location} にデバイスがありません。`,
  },
};

function App() {
  const texts = APP_MESSAGES[getCurrentLocale()];
  // 開発環境と本番環境でWebSocket URLを切り替え
  const wsUrl = import.meta.env.DEV 
    ? (import.meta.env.VITE_WS_URL || 'wss://localhost:8080/ws')  // 開発時は環境変数またはデフォルト値
    : `${window.location.protocol === 'https:' ? 'wss:' : 'ws:'}//${window.location.host}/ws`; // 本番時は現在のホストを使用
  
  // Log notification state
  const [logs, setLogs] = useState<LogEntry[]>([]);
  const [unreadCount, setUnreadCount] = useState(0);

  // Use a ref to store the logManager methods to avoid circular dependency
  const logManagerRef = useRef<ReturnType<typeof useLogNotifications> | null>(null);

  const echonet = usePropertyDescriptions(wsUrl, (message) => {
    // Handle log notifications
    if (message.type === 'log_notification') {
      logManagerRef.current?.handleLogNotification(message);
    } else if (message.type === 'device_online') {
      logManagerRef.current?.handleDeviceOnlineNotification(message);
    } else if (message.type === 'device_offline') {
      logManagerRef.current?.handleDeviceOfflineNotification(message);
    }
  }, () => {
    // Clear WebSocket connection errors when successfully connected
    logManagerRef.current?.clearByCategory('WebSocket');
  });

  // Create a memoized alias resolution function
  const resolveDeviceAlias = useCallback((ip: string, eoj: string) => {
    const deviceKey = `${ip} ${eoj}`;
    const device = echonet.devices[deviceKey];
    if (!device) return null;
    
    const { aliasName } = deviceHasAlias(device, echonet.devices, echonet.aliases);
    return aliasName || null;
  }, [echonet.devices, echonet.aliases]);

  // Helper function to get device display name
  const getDeviceDisplayName = useCallback((target: string) => {
    const device = echonet.devices[target];
    if (!device) return target;
    
    const { aliasName } = deviceHasAlias(device, echonet.devices, echonet.aliases);
    if (aliasName) return aliasName;
    
    return `${device.ip} ${device.eoj}`;
  }, [echonet.devices, echonet.aliases]);


  // Helper function to format error message with context
  const formatErrorMessage = useCallback((operation: ErrorOperation, context?: { target?: string; epc?: string; value?: PropertyValue; alias?: string }) => {
    const currentLocale = getCurrentLocale();
    const template = ERROR_MESSAGE_TEMPLATES[operation]?.[currentLocale];
    
    if (!template) {
      return operation; // Fallback to operation name
    }

    let message: string = template;
    const replacements: Record<string, string> = {};

    // Collect replacement values based on context
    if (context) {
      if (context.target) {
        replacements.deviceName = getDeviceDisplayName(context.target);
      }
      if (context.epc && context.target) {
        const device = echonet.devices[context.target];
        if (device) {
          const classCode = echonet.getDeviceClassCode(device);
          replacements.propertyName = getPropertyName(context.epc, echonet.propertyDescriptions, classCode);
        }
      }
      if (context.value !== undefined) {
        // Get property descriptor for formatting
        let descriptor = undefined;
        if (context.epc && context.target) {
          const device = echonet.devices[context.target];
          if (device) {
            const classCode = echonet.getDeviceClassCode(device);
            descriptor = getPropertyDescriptor(context.epc, echonet.propertyDescriptions, classCode);
          }
        }
        replacements.value = formatPropertyValue(context.value, descriptor);
      }
      if (context.alias) {
        replacements.alias = context.alias;
      }
    }

    // Replace placeholders in template
    Object.entries(replacements).forEach(([key, value]) => {
      message = message.replace(new RegExp(`\\{${key}\\}`, 'g'), value);
    });

    return message;
  }, [echonet, getDeviceDisplayName]);

  // Helper function to create error notification
  const createErrorNotification = useCallback((operation: ErrorOperation, error: unknown, context?: { target?: string; epc?: string; value?: PropertyValue; alias?: string; groupName?: string }) => {
    // Get error message from error object
    const errorMessage = commandErrorMessage(error);
    
    // Format localized error message
    const detailedMessage = formatErrorMessage(operation, context);
    
    const errorEntry: LogEntry = {
      id: generateLogEntryId('error'),
      level: 'ERROR',
      message: `${detailedMessage}: ${errorMessage}`,
      time: new Date().toISOString(),
      attributes: { category: 'User Action' },
      isRead: false
    };
    logManagerRef.current?.addLogEntry(errorEntry);
  }, [formatErrorMessage]);

  // Log notification handlers
  const logManager = useLogNotifications({ 
    resolveAlias: resolveDeviceAlias,
    onLogsChange: (newLogs, newUnreadCount) => {
      setLogs(newLogs);
      setUnreadCount(newUnreadCount);
    }
  });

  // Store logManager methods in ref for use in callbacks defined above.
  // Must be in useEffect (not during render) per react-hooks/refs rule.
  // Safe: the ref is only read from event handlers and WebSocket message
  // callbacks, which fire after commit, so they always see the latest value.
  useEffect(() => {
    logManagerRef.current = logManager;
  });

  const cardExpansion = useCardExpansion();
  
  // Compute isConnected from connectionState to avoid unnecessary re-renders
  const isConnected = echonet.connectionState === 'connected';
  
  // Diagnostic log callback for auto-reconnect issues
  const handleDiagnosticLog = useCallback((level: 'INFO' | 'WARN', message: string, attributes?: Record<string, unknown>) => {
    const diagnosticEntry: LogEntry = {
      id: generateLogEntryId('diagnostic'),
      level,
      message,
      time: new Date().toISOString(),
      attributes: attributes || {},
      isRead: false
    };
    logManagerRef.current?.addLogEntry(diagnosticEntry);
  }, []);

  // Auto-reconnect when page/browser becomes active and auto-disconnect when hidden
  useAutoReconnect({
    connectionState: echonet.connectionState,
    connect: echonet.connect,
    disconnect: echonet.disconnect,
    checkConnection: echonet.checkConnection,
    onDiagnosticLog: handleDiagnosticLog,
  });
  
  // Loading state for update operations
  const [updatingDevices, setUpdatingDevices] = useState<Set<string>>(new Set());
  // Track alias operations loading state
  const [aliasLoading, setAliasLoading] = useState(false);
  // Loading state for delete operations
  const [deletingDevices, setDeletingDevices] = useState<Set<string>>(new Set());
  // Loading state for global offline refresh
  const [isUpdatingAllOffline, setIsUpdatingAllOffline] = useState(false);
  
  // Group management states
  const [isCreatingGroup, setIsCreatingGroup] = useState(false);
  const [editingGroupName, setEditingGroupName] = useState<string | null>(null);
  const [editingGroupMembers, setEditingGroupMembers] = useState<string | null>(null);
  const [groupOperationLoading, setGroupOperationLoading] = useState(false);
  const [newGroupTabName, setNewGroupTabName] = useState<string | null>(null);
  const [pendingGroupName, setPendingGroupName] = useState<string | null>(null);
  const [isLocationSettingsOpen, setIsLocationSettingsOpen] = useState(false);
  const isAutoSelectingRef = useRef(false);

  // Get all tab IDs (location IDs + groups + new group tab if creating)
  const tabIds = useMemo(() => {
    const baseTabIds = getAllTabs(echonet.devices, echonet.groups, echonet.locationSettings);
    const additionalTabs = [];
    if (newGroupTabName) additionalTabs.push(newGroupTabName);
    if (pendingGroupName && !baseTabIds.includes(pendingGroupName)) additionalTabs.push(pendingGroupName);
    return [...baseTabIds, ...additionalTabs];
  }, [echonet.devices, echonet.groups, echonet.locationSettings, newGroupTabName, pendingGroupName]);

  // Split tabs into location tabs and group tabs for rendering
  const { locationTabs, groupTabs } = useMemo(() => ({
    locationTabs: tabIds.filter(tabId => !tabId.startsWith('@')),
    groupTabs: tabIds.filter(tabId => tabId.startsWith('@')),
  }), [tabIds]);

  // Get location tabs with separator markers for tab bar rendering
  // Filter out Dashboard and All first, then get pure location tabs with separators
  const locationTabsWithSeparators = useMemo(() => {
    const pureLocationTabs = locationTabs.filter(tabId => tabId !== 'Dashboard' && tabId !== 'All');
    return getTabsWithSeparators(pureLocationTabs, echonet.locationSettings.order);
  }, [locationTabs, echonet.locationSettings.order]);

  // Use persistent tab selection
  const { selectedTab, selectTab } = usePersistedTab(tabIds, 'All');

  // Auto-select new group tab when it's created
  useEffect(() => {
    if (newGroupTabName && isCreatingGroup && tabIds.includes(newGroupTabName)) {
      isAutoSelectingRef.current = true;
      selectTab(newGroupTabName);
      // Reset the flag after a short delay
      setTimeout(() => {
        isAutoSelectingRef.current = false;
      }, 100);
    }
  }, [newGroupTabName, isCreatingGroup, tabIds, selectTab]);

  // Auto-select pending group tab when it's created
  useEffect(() => {
    if (pendingGroupName && editingGroupMembers === pendingGroupName && tabIds.includes(pendingGroupName)) {
      isAutoSelectingRef.current = true;
      selectTab(pendingGroupName);
      // Reset the flag after a short delay
      setTimeout(() => {
        isAutoSelectingRef.current = false;
      }, 100);
    }
  }, [pendingGroupName, editingGroupMembers, tabIds, selectTab]);

  // Cancel group creation when switching away from the new group tab
  useEffect(() => {
    if (isCreatingGroup && newGroupTabName && selectedTab !== newGroupTabName && !isAutoSelectingRef.current) {
      setIsCreatingGroup(false);
      setNewGroupTabName(null);
    }
    // Also cancel pending group creation
    if (pendingGroupName && editingGroupMembers === pendingGroupName && selectedTab !== pendingGroupName && !isAutoSelectingRef.current) {
      setPendingGroupName(null);
      setEditingGroupMembers(null);
    }
  }, [selectedTab, isCreatingGroup, newGroupTabName, pendingGroupName, editingGroupMembers]);

  // Property change handler
  const handlePropertyChange = async (target: string, epc: string, value: PropertyValue) => {
    try {
      await echonet.setDeviceProperties(target, { [epc]: value });
    } catch (error) {
      console.error('Failed to change property:', error);
      createErrorNotification('property_change', error, { target, epc, value });
      // 呼び出し元（スイッチ等）が表示を元に戻して失敗を示せるよう、もう一度投げる
      throw error;
    }
  };

  // Update properties handler
  const handleUpdateProperties = async (target: string) => {
    try {
      // Add device to updating set
      setUpdatingDevices(prev => new Set([...prev, target]));
      
      // Check if the device is offline to determine if we need to force update
      const device = echonet.devices[target];
      const force = device?.isOffline || false;
      
      await echonet.updateDeviceProperties([target], force);
    } catch (error) {
      console.error('Failed to update properties:', error);
      createErrorNotification('update_properties', error, { target });
    } finally {
      // Remove device from updating set
      setUpdatingDevices(prev => {
        const newSet = new Set(prev);
        newSet.delete(target);
        return newSet;
      });
    }
  };

  // Delete device handler
  const handleDeleteDevice = async (target: string) => {
    try {
      // Add device to deleting set
      setDeletingDevices(prev => new Set([...prev, target]));
      
      console.log('Deleting device:', target);
      await echonet.deleteDevice(target);
    } catch (error) {
      console.error('Failed to delete device:', error);
      createErrorNotification('delete_device', error, { target });
    } finally {
      // Remove device from deleting set
      setDeletingDevices(prev => {
        const newSet = new Set(prev);
        newSet.delete(target);
        return newSet;
      });
    }
  };

  // Update all offline devices handler
  const handleUpdateAllOfflineDevices = async () => {
    if (allOfflineDevices.length === 0) return;
    
    try {
      setIsUpdatingAllOffline(true);
      
      // Get all offline device targets
      const offlineTargets = allOfflineDevices.map(device => `${device.ip} ${device.eoj}`);
      
      // Update all offline devices with force=true
      await echonet.updateDeviceProperties(offlineTargets, true);
    } catch (error) {
      console.error('Failed to update all offline devices:', error);
      createErrorNotification('update_all_offline', error);
    } finally {
      setIsUpdatingAllOffline(false);
    }
  };

  // Add alias handler
  const handleAddAlias = async (alias: string, target: string) => {
    try {
      setAliasLoading(true);
      await echonet.addAlias(alias, target);
    } catch (error) {
      console.error('Failed to add alias:', error);
      createErrorNotification('add_alias', error, { alias, target });
      throw error; // Re-throw to let AliasEditor handle the error
    } finally {
      setAliasLoading(false);
    }
  };

  // Delete alias handler
  const handleDeleteAlias = async (alias: string) => {
    try {
      setAliasLoading(true);
      await echonet.deleteAlias(alias);
    } catch (error) {
      console.error('Failed to delete alias:', error);
      createErrorNotification('delete_alias', error, { alias });
      throw error; // Re-throw to let AliasEditor handle the error
    } finally {
      setAliasLoading(false);
    }
  };

  // Group handlers
  const handleCreateGroup = async (groupName: string) => {
    // Instead of creating empty group, transition to member editing mode
    setIsCreatingGroup(false);
    setNewGroupTabName(null);
    setPendingGroupName(groupName);
    setEditingGroupMembers(groupName);
    // selectTab will be called via useEffect when tabIds is updated
  };

  const handleRenameGroup = async (oldName: string, newName: string) => {
    try {
      setGroupOperationLoading(true);
      // Get current members
      const members = echonet.groups[oldName] || [];
      // Create new group with members
      await echonet.addGroup(newName, members);
      // Delete old group
      await echonet.deleteGroup(oldName);
      setEditingGroupName(null);
      selectTab(newName); // Switch to the renamed group tab
    } catch (error) {
      console.error('Failed to rename group:', error);
      throw error;
    } finally {
      setGroupOperationLoading(false);
    }
  };

  const handleDeleteGroup = async (groupName: string) => {
    try {
      setGroupOperationLoading(true);
      await echonet.deleteGroup(groupName);
      selectTab('All'); // Switch to All tab after deletion
    } catch (error) {
      console.error('Failed to delete group:', error);
    } finally {
      setGroupOperationLoading(false);
    }
  };


  // Function to get devices for a specific tab ID
  const getDevicesForTab = (tabId: string) => {
    return getDevicesForTabHelper(tabId, echonet.devices, echonet.groups);
  };

  // Helper function to render tab triggers (reduces code duplication)
  const renderTabTrigger = useCallback((tabId: string, showStatusIndicators: boolean, showDeviceCount: boolean, additionalClassName?: string) => {
    // Inline helper call to avoid stale closure issues with getDevicesForTab
    const tabDevices = getDevicesForTabHelper(tabId, echonet.devices, echonet.groups);
    const hasOperational = hasAnyOperationalDevice(tabDevices);
    const hasFaulty = hasAnyFaultyDevice(tabDevices);
    const displayName = getTabDisplayName(tabId, echonet.devices, echonet.propertyDescriptions, echonet.locationSettings);

    return (
      <TabsTrigger
        key={tabId}
        value={tabId}
        className={cn(
          "data-[state=active]:bg-primary data-[state=active]:text-primary-foreground data-[state=active]:shadow-lg data-[state=active]:shadow-primary/20 border border-border/50 bg-card/50 px-2.5 sm:px-3.5 py-2 sm:py-2.5 text-xs sm:text-sm rounded-xl transition-all duration-200 data-[state=inactive]:hover:bg-accent data-[state=inactive]:hover:text-accent-foreground",
          additionalClassName
        )}
        data-testid={`tab-${tabId}`}
      >
        <div className="flex items-center gap-1.5">
          {showStatusIndicators && (
            <div className="flex items-center gap-1">
              <div
                className={`w-2 h-2 rounded-full transition-all duration-300 ${
                  hasOperational
                    ? 'bg-teal-400 shadow-[0_0_6px_2px_hsl(160_75%_50%/0.5)]'
                    : 'border border-muted-foreground/40 bg-transparent'
                }`}
                title={hasOperational ? texts.powerOn : texts.powerOff}
              />
              {hasFaulty && (
                <div
                  className="w-2 h-2 rounded-full bg-red-500 shadow-[0_0_6px_2px_hsl(0_80%_55%/0.5)]"
                  title={texts.fault}
                />
              )}
            </div>
          )}
          <span>{displayName}</span>
          {showDeviceCount && (
            <span className="ml-1 text-[10px] sm:text-xs opacity-70">({tabDevices.length})</span>
          )}
        </div>
      </TabsTrigger>
    );
  }, [echonet.devices, echonet.groups, echonet.propertyDescriptions, echonet.locationSettings, texts]);

  // Get all offline devices
  const allOfflineDevices = Object.values(echonet.devices).filter(device => device.isOffline);

  // Get unique location values from all devices for the location settings dropdown
  const availableLocations = useMemo(() => {
    const locationSet = new Set<string>();
    Object.values(echonet.devices).forEach(device => {
      // EPC 0x81 is Installation location
      const locationProp = device.properties['81'];
      if (locationProp?.string) {
        locationSet.add(locationProp.string);
      }
    });
    return Array.from(locationSet).sort();
  }, [echonet.devices]);

  return (
    <div className="min-h-screen bg-background text-foreground" style={{ scrollBehavior: 'smooth', scrollPaddingTop: '4rem' }}>
      {/* Sticky Header */}
      <div className="sticky top-0 z-50 bg-background/70 backdrop-blur-md backdrop-saturate-150 border-b border-border/50 shadow-sm transition-all duration-200" style={{ willChange: 'transform' }}>
        <div className="container mx-auto px-4 py-2">
          <div className="flex justify-between items-center">
            <div className="flex items-center gap-1.5 sm:gap-2">
              <img src="/favicon.svg" alt="" className="hidden min-[360px]:block size-6 sm:size-8 shrink-0" />
              <h1 className="text-xl sm:text-3xl font-bold font-display tracking-tight bg-gradient-to-r from-primary to-teal-400 bg-clip-text text-transparent">ECHONET List</h1>
            </div>
            <div className="flex items-center gap-1 sm:gap-2">
              {/* Refresh All Offline Button */}
              <RefreshAllOfflineButton
                offlineDevices={allOfflineDevices}
                onRefreshAll={handleUpdateAllOfflineDevices}
                isUpdating={isUpdatingAllOffline}
                isConnected={isConnected}
              />

              <ConnectionStatusBadge connectionState={echonet.connectionState} />

              {/* Notification Bell */}
              <NotificationBell
                logs={logs}
                unreadCount={unreadCount}
                onMarkAllAsRead={logManager.markAllAsRead}
                onClearAll={logManager.clearAllLogs}
                connectedAt={echonet.connectedAt}
                serverStartupTime={echonet.serverStartupTime}
                onDiscoverDevices={echonet.discoverDevices}
              />
            </div>
          </div>
        </div>
      </div>

      {/* Main Content */}
      <div className={cn("container mx-auto p-4", selectedTab === 'Dashboard' && "max-md:py-2")}>
        {Object.keys(echonet.devices).length === 0 ? (
          <Card>
            <CardContent className="pt-6">
              <p className="text-center text-muted-foreground">
                {echonet.connectionState === 'connected' 
                  ? (echonet.initialStateReceived 
                      ? texts.noDevicesDiscover
                      : texts.noInitialState
                    )
                  : texts.cannotConnect(echonet.connectionState)
                }
              </p>
            </CardContent>
          </Card>
        ) : (
          <Tabs value={selectedTab} onValueChange={selectTab} className="w-full" data-testid="device-tabs">
            <div className={cn("w-full mb-4", selectedTab === 'Dashboard' && "scroll-fade-right max-md:mb-2")}>
              <TabsList className={cn(
                "w-full h-auto p-2 bg-muted flex gap-2",
                // Mobile scroll behavior:
                // - Dashboard: horizontal scroll (一覧性重視 - prioritizes overview)
                // - Other tabs: wrap (詳細重視 - prioritizes detailed view)
                selectedTab === 'Dashboard'
                  ? "flex-nowrap overflow-x-auto justify-start scrollbar-hide"
                  : "flex-wrap justify-between",
                // Desktop (sm and above): always wrap
                "sm:flex-wrap sm:overflow-visible sm:justify-between"
              )}>
              {/* Dashboard and All tabs - no status indicators */}
              {locationTabs.filter(tabId => tabId === 'Dashboard' || tabId === 'All').map((tabId) =>
                renderTabTrigger(tabId, false, false)
              )}
              {/* Location-specific tabs with separators */}
              {/* When Dashboard is selected, hide location-specific tabs and separators on mobile */}
              {locationTabsWithSeparators.map((item, index) => {
                if (item.type === 'separator') {
                  const hideOnMobileWhenDashboard = selectedTab === 'Dashboard';
                  return (
                    <div
                      key={`separator-${index}`}
                      // Purely visual divider: a tablist may only own tabs
                      aria-hidden="true"
                      data-testid="location-separator"
                      className={cn(
                        "w-px mx-0.5 self-stretch flex-shrink-0 bg-border",
                        hideOnMobileWhenDashboard && "hidden md:block"
                      )}
                    />
                  );
                }
                // Type narrowing: item.type === 'tab' guarantees item.id exists
                const hideOnMobileWhenDashboard = selectedTab === 'Dashboard';
                return renderTabTrigger(
                  item.id,
                  true,
                  true,
                  hideOnMobileWhenDashboard ? "hidden md:flex" : undefined
                );
              })}
              {/* Location Settings Button - after location tabs, before group tabs */}
              <Button
                variant="ghost"
                size="sm"
                onClick={() => setIsLocationSettingsOpen(true)}
                className="h-8 px-2 sm:px-3 text-xs sm:text-sm"
                // Label text is hidden on mobile, leaving only the icon
                title={texts.locationSettings}
                aria-label={texts.locationSettings}
                data-testid="location-settings-button"
              >
                <Settings className="h-3 w-3 sm:mr-1" />
                <span className="hidden sm:inline">{texts.location}</span>
              </Button>
              {/* Group tabs (@prefix) - always show status indicators */}
              {groupTabs.map((tabId) => renderTabTrigger(tabId, true, true))}
              {/* Add Group Button */}
              <Button
                variant="ghost"
                size="sm"
                onClick={() => {
                  // Avoid colliding with an existing (or pending) group tab
                  const tempTabName = getUnusedGroupName(texts.newGroupTabName, [
                    ...Object.keys(echonet.groups),
                    ...(pendingGroupName ? [pendingGroupName] : []),
                  ]);
                  setNewGroupTabName(tempTabName);
                  setIsCreatingGroup(true);
                }}
                disabled={isCreatingGroup || !isConnected}
                className="h-8 px-2 sm:px-3 text-xs sm:text-sm"
                // Label text is hidden on mobile, leaving only the icon
                aria-label={texts.newGroup}
                data-testid="add-group-button"
              >
                <Plus className="h-3 w-3 sm:mr-1" />
                <span className="hidden sm:inline">{texts.newGroup}</span>
              </Button>
              </TabsList>
            </div>
            
            
            {tabIds.map((tabId) => {
              const isDashboard = tabId === 'Dashboard';
              return (
              <TabsContent key={tabId} value={tabId} className="space-y-4" data-testid={`tab-content-${tabId}`}>
                {/* Dashboard tab uses dedicated layout component with compact device cards grouped by location */}
                {isDashboard && (
                  <DashboardTabContent
                    devices={echonet.devices}
                    aliases={echonet.aliases}
                    propertyDescriptions={echonet.propertyDescriptions}
                    locationSettings={echonet.locationSettings}
                    onPropertyChange={handlePropertyChange}
                    isConnected={isConnected}
                    onSelectTab={selectTab}
                  />
                )}

                {/* Show group creation interface if creating a new group in this tab */}
                {!isDashboard && tabId === newGroupTabName && isCreatingGroup && (
                  <Card className="mb-4">
                    <CardContent className="pt-6">
                      <GroupNameEditor
                        groupName="@"
                        existingGroups={[...Object.keys(echonet.groups), ...(pendingGroupName ? [pendingGroupName] : [])]}
                        onSave={handleCreateGroup}
                        onCancel={() => {
                          setIsCreatingGroup(false);
                          setNewGroupTabName(null);
                          selectTab('All');
                        }}
                        isLoading={false}
                        isConnected={isConnected}
                      />
                    </CardContent>
                  </Card>
                )}
                
                {/* Show group management panel for group tabs (but not for pending groups) */}
                {!isDashboard && tabId.startsWith('@') && !editingGroupName && tabId !== newGroupTabName && tabId !== pendingGroupName && (
                  <GroupManagementPanel
                    groupName={tabId}
                    onRename={() => setEditingGroupName(tabId)}
                    onDelete={() => handleDeleteGroup(tabId)}
                    onEditMembers={() => setEditingGroupMembers(tabId)}
                    isEditingMembers={editingGroupMembers === tabId}
                    onDoneEditingMembers={() => {
                      setEditingGroupMembers(null);
                      // Clear pending group name if this was a new group
                      if (pendingGroupName === tabId) {
                        setPendingGroupName(null);
                      }
                    }}
                    isConnected={isConnected}
                    devices={getDevicesForTab(tabId)}
                    onPropertyChange={handlePropertyChange}
                    addLogEntry={logManager.addLogEntry}
                  />
                )}
                
                {/* Show group name editor if editing group name */}
                {!isDashboard && editingGroupName === tabId && (
                  <Card>
                    <CardContent className="pt-6">
                      <GroupNameEditor
                        groupName={tabId}
                        existingGroups={Object.keys(echonet.groups).filter(g => g !== tabId)}
                        onSave={(newName) => handleRenameGroup(tabId, newName)}
                        onCancel={() => setEditingGroupName(null)}
                        isLoading={groupOperationLoading}
                        isConnected={isConnected}
                      />
                    </CardContent>
                  </Card>
                )}
                
                {/* Show member editor if editing members */}
                {!isDashboard && editingGroupMembers === tabId ? (
                  <GroupMemberEditor
                    groupName={tabId}
                    groupMembers={echonet.groups[tabId] || []}
                    allDevices={echonet.devices}
                    aliases={echonet.aliases}
                    onAddToGroup={async (group, devices) => {
                      await echonet.addToGroup(group, devices);
                      // If this is a pending group, mark it as created
                      if (pendingGroupName === group) {
                        setPendingGroupName(null);
                      }
                    }}
                    onRemoveFromGroup={async (group, devices) => {
                      await echonet.removeFromGroup(group, devices);
                    }}
                    propertyDescriptions={echonet.propertyDescriptions}
                    getDeviceClassCode={echonet.getDeviceClassCode}
                    isLoading={groupOperationLoading}
                    onDone={pendingGroupName === tabId ? () => {
                      setEditingGroupMembers(null);
                      setPendingGroupName(null);
                    } : undefined}
                    isConnected={isConnected}
                  />
                ) : !isDashboard && tabId !== newGroupTabName && (
                  <div className="grid grid-cols-1 sm:grid-cols-2 lg:grid-cols-3 xl:grid-cols-4 2xl:grid-cols-6 gap-3 sm:gap-4">
                  {meterCards(getDevicesForTab(tabId)).map((device) => {
                    const deviceKey = `${device.ip} ${device.eoj}`;
                    
                    return (
                      <DeviceCard
                        key={deviceKey}
                        device={device}
                        isExpanded={cardExpansion.isCardExpanded(deviceKey)}
                        onToggleExpansion={() => cardExpansion.toggleCard(deviceKey)}
                        onPropertyChange={handlePropertyChange}
                        onUpdateProperties={handleUpdateProperties}
                        updatingDevices={updatingDevices}
                        propertyDescriptions={echonet.propertyDescriptions}
                        getDeviceClassCode={echonet.getDeviceClassCode}
                        devices={echonet.devices}
                        aliases={echonet.aliases}
                        onAddAlias={handleAddAlias}
                        onDeleteAlias={handleDeleteAlias}
                        isAliasLoading={aliasLoading}
                        isConnected={isConnected}
                        onDeleteDevice={handleDeleteDevice}
                        isDeletingDevice={deletingDevices.has(deviceKey)}
                        connection={echonet.connection}
                        serverStartupTime={echonet.serverStartupTime}
                      />
                    );
                  })}
                  </div>
                )}
                
                {!isDashboard && !editingGroupMembers && tabId !== newGroupTabName && getDevicesForTab(tabId).length === 0 && (
                  <Card>
                    <CardContent className="pt-6">
                      <p className="text-center text-muted-foreground">
                        {tabId === 'All' 
                          ? texts.noDevices
                          : tabId.startsWith('@') 
                            ? texts.noDevicesInGroup(tabId)
                            : texts.noDevicesIn(translateLocationId(tabId))
                        }
                      </p>
                    </CardContent>
                  </Card>
                )}
              </TabsContent>
              );
            })}
          </Tabs>
        )}
      </div>

      {/* Location Settings Dialog */}
      <Suspense fallback={null}>
        <LocationSettingsDialog
          isOpen={isLocationSettingsOpen}
          onOpenChange={setIsLocationSettingsOpen}
          locationSettings={echonet.locationSettings}
          availableLocations={availableLocations}
          devices={echonet.devices}
          propertyDescriptions={echonet.propertyDescriptions}
          onAddLocationAlias={echonet.addLocationAlias}
          onDeleteLocationAlias={echonet.deleteLocationAlias}
          onSetLocationOrder={echonet.setLocationOrder}
          isConnected={isConnected}
        />
      </Suspense>
    </div>
  );
}

export default App;
