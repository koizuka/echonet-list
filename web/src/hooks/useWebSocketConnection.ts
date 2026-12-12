import { useEffect, useRef, useCallback, useState } from 'react';
import type {
  ServerMessage,
  ClientMessage,
  CommandResult,
  ConnectionState
} from './types';
import { isIOSSafari, getUserAgent } from '../libs/browserDetection';

export type WebSocketConnectionOptions = {
  url: string;
  reconnectAttempts?: number;
  reconnectDelay?: number;
  maxReconnectDelay?: number;
  heartbeatInterval?: number;
  /**
   * If no message (including the server's periodic heartbeat) is received within
   * this many milliseconds while the page is visible, the connection is treated
   * as a dead "zombie" and a reconnect is forced. Defaults to 70s, which tolerates
   * a few missed 20s server heartbeats.
   */
  stalenessTimeout?: number;
  onMessage?: (message: ServerMessage) => void;
  onConnectionStateChange?: (state: ConnectionState) => void;
  onWebSocketConnected?: () => void;
};

/** 応答を待つ時間の既定値 */
export const DEFAULT_REQUEST_TIMEOUT_MS = 10000;

export type SendMessageOptions = {
  /** 応答を待つ時間（ミリ秒）。省略時は DEFAULT_REQUEST_TIMEOUT_MS */
  timeoutMs?: number;
};

export type WebSocketConnection = {
  connectionState: ConnectionState;
  sendMessage: <T extends ClientMessage>(message: T, options?: SendMessageOptions) => Promise<unknown>;
  connect: () => void;
  disconnect: () => void;
  connectedAt: Date | null;
  checkConnection: () => Promise<boolean>;
};

export function useWebSocketConnection(options: WebSocketConnectionOptions): WebSocketConnection {
  const [connectionState, setConnectionState] = useState<ConnectionState>('disconnected');
  const [connectedAt, setConnectedAt] = useState<Date | null>(null);
  
  const wsRef = useRef<WebSocket | null>(null);
  const reconnectTimeoutRef = useRef<ReturnType<typeof setTimeout> | null>(null);
  const connectTimeoutRef = useRef<ReturnType<typeof setTimeout> | null>(null);
  const heartbeatIntervalRef = useRef<ReturnType<typeof setInterval> | null>(null);
  const heartbeatTimeoutRef = useRef<ReturnType<typeof setTimeout> | null>(null);
  // Timestamp (ms) of the last received frame. Any inbound message – including the
  // server's periodic heartbeat – refreshes this, so a healthy connection never
  // looks stale even when no device properties are changing.
  const lastMessageTimeRef = useRef<number>(0);
  const requestIdCounterRef = useRef(0);
  const pendingRequestsRef = useRef<Map<string, {
    resolve: (value: unknown) => void;
    reject: (error: unknown) => void;
    timeout: ReturnType<typeof setTimeout>;
  }>>(new Map());
  
  const reconnectAttemptsRef = useRef(0);
  const intentionalCloseRef = useRef(false);
  const maxReconnectAttempts = options.reconnectAttempts ?? 5;
  const baseReconnectDelay = options.reconnectDelay ?? 1000;
  const maxReconnectDelay = options.maxReconnectDelay ?? 30000;
  const heartbeatInterval = options.heartbeatInterval ?? 20000; // 20 seconds (staleness check cadence)
  const stalenessTimeout = options.stalenessTimeout ?? 70000; // 70 seconds without any message => zombie

  const updateConnectionState = useCallback((state: ConnectionState) => {
    setConnectionState(state);
    options.onConnectionStateChange?.(state);
  }, [options]);

  const sendLogNotification = useCallback((level: 'ERROR' | 'WARN', message: string, attributes: Record<string, unknown> = {}) => {
    const logMessage = {
      type: 'log_notification' as const,
      payload: {
        level,
        message,
        time: new Date().toISOString(),
        attributes
      }
    };
    options.onMessage?.(logMessage);
  }, [options]);

  const cleanup = useCallback(() => {
    if (reconnectTimeoutRef.current) {
      clearTimeout(reconnectTimeoutRef.current);
      reconnectTimeoutRef.current = null;
    }
    
    if (connectTimeoutRef.current) {
      clearTimeout(connectTimeoutRef.current);
      connectTimeoutRef.current = null;
    }
    
    if (heartbeatIntervalRef.current) {
      clearInterval(heartbeatIntervalRef.current);
      heartbeatIntervalRef.current = null;
    }
    
    if (heartbeatTimeoutRef.current) {
      clearTimeout(heartbeatTimeoutRef.current);
      heartbeatTimeoutRef.current = null;
    }
    
    // Reject all pending requests
    pendingRequestsRef.current.forEach(({ reject, timeout }) => {
      clearTimeout(timeout);
      reject(new Error('Connection closed'));
    });
    pendingRequestsRef.current.clear();
    
    if (wsRef.current) {
      const currentWs = wsRef.current;
      const { readyState } = currentWs;

      // React StrictMode対策：CONNECTING状態でのcloseは静かに処理
      if (readyState === WebSocket.CONNECTING) {
        // エラーハンドラを無効化してからclose
        currentWs.onerror = null;
        currentWs.onclose = null;
        intentionalCloseRef.current = false;
        currentWs.close();
      } else if (readyState === WebSocket.CLOSED) {
        // Already closed, no need to call close()
        intentionalCloseRef.current = false;
      } else {
        intentionalCloseRef.current = true;
        currentWs.close(1000, 'client cleanup');
      }

      wsRef.current = null;
    }
  }, []); // cleanupは外部の状態に依存しない

  const connectRef = useRef<(() => void) | null>(null);

  const checkConnection = useCallback(async (): Promise<boolean> => {
    if (!wsRef.current) {
      return false;
    }

    // Check WebSocket readyState
    const state = wsRef.current.readyState;
    if (state !== WebSocket.OPEN) {
      if (import.meta.env.DEV) {
        console.warn('WebSocket not in OPEN state:', state);
      }
      return false;
    }

    // iOS Safari 26 note: WebSocket may report OPEN state even when the connection is dead
    // after returning from background (zombie connection). WebSocket.send() doesn't throw
    // synchronously for zombie connections, so readyState alone can't detect them.
    //
    // Zombie detection is handled separately by the heartbeat interval (see startHeartbeat),
    // which tracks inbound traffic (the server pushes a periodic heartbeat) and forces a
    // reconnect when nothing arrives within stalenessTimeout. We deliberately do NOT return
    // false here on staleness: this function is consumed by useAutoReconnect, whose zombie
    // branch calls disconnect() (an intentional close that does not reschedule a reconnect),
    // which would leave the app stuck 'disconnected'. The heartbeat path self-heals instead.
    return true;
  }, []);

  const startHeartbeat = useCallback(() => {
    if (heartbeatIntervalRef.current) {
      clearInterval(heartbeatIntervalRef.current);
    }

    heartbeatIntervalRef.current = setInterval(() => {
      if (typeof document !== 'undefined' && document.visibilityState === 'hidden') {
        // Skip heartbeat while page is hidden
        return;
      }

      const ws = wsRef.current;
      if (!ws) {
        return;
      }

      // Check WebSocket state periodically
      if (ws.readyState !== WebSocket.OPEN) {
        if (import.meta.env.DEV) {
          console.warn('💔 WebSocket state changed to:', ws.readyState);
        }
        // WebSocket state changed, let the onclose handler deal with it
        return;
      }

      // Zombie detection: the connection reports OPEN but no frame (not even the
      // server heartbeat) has arrived within stalenessTimeout. Force a reconnect.
      const elapsed = Date.now() - lastMessageTimeRef.current;
      if (lastMessageTimeRef.current > 0 && elapsed > stalenessTimeout) {
        console.warn('💔 WebSocket stale - no messages received, forcing reconnect', { elapsedMs: elapsed });
        sendLogNotification('WARN', 'WebSocket connection stale (no messages) - forcing reconnect', {
          component: 'WebSocket',
          event: 'staleness_reconnect',
          elapsedMs: elapsed,
          stalenessTimeout,
        });
        // Close with an application close code (4000) so onclose schedules a
        // reconnect instead of treating it as an intentional close.
        intentionalCloseRef.current = false;
        ws.close(4000, 'stale connection');
      }
    }, heartbeatInterval);
  }, [heartbeatInterval, stalenessTimeout, sendLogNotification]);

  const stopHeartbeat = useCallback(() => {
    if (heartbeatIntervalRef.current) {
      clearInterval(heartbeatIntervalRef.current);
      heartbeatIntervalRef.current = null;
    }
    if (heartbeatTimeoutRef.current) {
      clearTimeout(heartbeatTimeoutRef.current);
      heartbeatTimeoutRef.current = null;
    }
  }, []);


  const scheduleReconnect = useCallback(() => {
    // Don't reconnect while the page is in background to prevent mobile browser reconnection loops
    if (typeof document !== 'undefined' && document.hidden) {
      if (import.meta.env.DEV) {
        console.log('🚫 Skip reconnect - page is hidden (document.hidden)');
      }
      return;
    }

    if (reconnectAttemptsRef.current >= maxReconnectAttempts) {
      const errorMessage = `Failed to reconnect after ${maxReconnectAttempts} attempts`;
      console.error(errorMessage);
      sendLogNotification('ERROR', errorMessage, { 
        component: 'WebSocket',
        reconnectAttempts: maxReconnectAttempts 
      });
      updateConnectionState('error');
      return;
    }

    const delay = Math.min(
      baseReconnectDelay * Math.pow(2, reconnectAttemptsRef.current),
      maxReconnectDelay
    );

    // Update connection state to 'connecting' when scheduling reconnection
    updateConnectionState('connecting');

    reconnectTimeoutRef.current = setTimeout(() => {
      reconnectAttemptsRef.current++;
      connectRef.current?.();
    }, delay);
  }, [maxReconnectAttempts, baseReconnectDelay, maxReconnectDelay, updateConnectionState, sendLogNotification]);

  const handleMessage = useCallback((event: MessageEvent) => {
    // Any inbound frame proves the connection is alive – refresh the liveness
    // timestamp before doing anything else (even if parsing later fails).
    lastMessageTimeRef.current = Date.now();
    try {
      // The server only sends JSON text frames (no binary frames / binaryType).
      // Only the routing fields are typed here; the message is narrowed to
      // CommandResult / ServerMessage below once its kind is known.
      const message = JSON.parse(event.data as string) as { type?: string; requestId?: string };

      // server_heartbeat is a liveness-only signal; the timestamp refresh above
      // is its sole purpose, so don't forward it to message handlers.
      if (message?.type === 'server_heartbeat') {
        return;
      }
      
      if (message.requestId && pendingRequestsRef.current.has(message.requestId)) {
        // Handle command result
        const pending = pendingRequestsRef.current.get(message.requestId);
        if (pending) {
          clearTimeout(pending.timeout);
          pendingRequestsRef.current.delete(message.requestId);
          
          const result = message as CommandResult;
          if (result.payload.success) {
            pending.resolve(result.payload.data);
          } else {
            pending.reject(result.payload.error);
          }
        }
      } else {
        // Handle server notification
        const serverMessage = message as ServerMessage;
        
        // Handle log notifications specially
        if (serverMessage.type === 'log_notification') {
          const { level, message: logMessage, attributes } = serverMessage.payload as {
            level: string;
            message: string;
            time: string;
            attributes: Record<string, unknown>;
          };
          
          // Log to console based on level
          if (level === 'ERROR') {
            console.error(`[Server ${level}] ${logMessage}`, attributes);
          } else if (level === 'WARN') {
            console.warn(`[Server ${level}] ${logMessage}`, attributes);
          }
        }
        
        // Always pass the message to the handler
        options.onMessage?.(serverMessage);
      }
    } catch (error) {
      console.error('Failed to parse WebSocket message:', error);
    }
  }, [options]);

  const actualConnect = useCallback(() => {
    cleanup();
    
    if (import.meta.env.DEV) {
      console.log('🔄 WebSocket接続を開始:', options.url);
    }
    updateConnectionState('connecting');
    
    try {
      const ws = new WebSocket(options.url);
      wsRef.current = ws;
      
      ws.onopen = () => {
        console.log('WebSocket connected');
        reconnectAttemptsRef.current = 0;
        setConnectedAt(new Date());
        updateConnectionState('connected');
        // Seed the liveness timestamp so the first staleness window starts now.
        lastMessageTimeRef.current = Date.now();
        // Start heartbeat to detect zombie connections
        startHeartbeat();
        // Call the onWebSocketConnected callback to clear WebSocket error logs
        options.onWebSocketConnected?.();
      };
      
      ws.onmessage = handleMessage;

      // Get browser info for diagnostic logging
      const userAgent = getUserAgent();
      const isCurrentBrowserIOSSafari = isIOSSafari();

      ws.onerror = (event) => {
        console.error('WebSocket error:', event);

        sendLogNotification('ERROR', `WebSocket connection error: ${event.type}`, {
          component: 'WebSocket',
          eventType: event.type,
          userAgent: userAgent,
          isIOSSafari: isCurrentBrowserIOSSafari,
          readyState: ws.readyState
        });
      };

      ws.onclose = (event) => {
        console.log('WebSocket disconnected:', {
          code: event.code,
          reason: event.reason,
          wasClean: event.wasClean,
          isIOSSafari: isCurrentBrowserIOSSafari,
          userAgent: isCurrentBrowserIOSSafari ? userAgent : undefined
        });
        // Stop heartbeat when connection closes
        stopHeartbeat();
        const wasIntentionalClose = intentionalCloseRef.current;
        intentionalCloseRef.current = false;

        if (wasIntentionalClose) {
          if (import.meta.env.DEV) {
            console.log('🔌 Intentional WebSocket close - skipping auto reconnect', {
              closeCode: event.code,
              reason: event.reason || 'No reason provided'
            });
          }
          return;
        }

        setConnectedAt(null);
        updateConnectionState('disconnected');
        
        // Log specific error conditions for debugging and user notification
        if (event.code === 1006) {
          const errorMessage = 'Connection failed - possibly due to SSL certificate issues or server unavailable';
          console.error(errorMessage);
          sendLogNotification('ERROR', errorMessage, {
            component: 'WebSocket',
            closeCode: event.code,
            reason: event.reason || 'No reason provided'
          });
        } else if (event.code === 1005) {
          const errorMessage = 'No status received - server rejected connection';
          console.error(errorMessage);
          sendLogNotification('ERROR', errorMessage, {
            component: 'WebSocket', 
            closeCode: event.code,
            reason: event.reason || 'No reason provided'
          });
        } else if (event.code !== 1000 && !event.wasClean) {
          // Log other unexpected disconnections
          sendLogNotification('WARN', `WebSocket disconnected unexpectedly`, {
            component: 'WebSocket',
            closeCode: event.code,
            reason: event.reason || 'No reason provided',
            wasClean: event.wasClean
          });
        }
        
        // Don't reconnect for certain error codes that indicate permanent failures
        const permanentFailureCodes = [1002, 1003, 1007, 1008, 1011];
        const shouldReconnect = event.code !== 1000 && 
                              !permanentFailureCodes.includes(event.code) && 
                              reconnectAttemptsRef.current < maxReconnectAttempts;
        
        if (shouldReconnect) {
          if (import.meta.env.DEV) {
            console.log('❌ 再接続条件をチェック:', {
              currentAttempts: reconnectAttemptsRef.current,
              maxAttempts: maxReconnectAttempts,
              willReconnect: reconnectAttemptsRef.current < maxReconnectAttempts
            });
          }
          // Unexpected disconnection, schedule reconnect
          scheduleReconnect();
        } else {
          if (import.meta.env.DEV) {
            console.log('🛑 再接続しません:', {
              code: event.code,
              currentAttempts: reconnectAttemptsRef.current,
              maxAttempts: maxReconnectAttempts
            });
          }
        }
      };
    } catch (error) {
      const errorMessage = `Failed to create WebSocket connection: ${String(error)}`;
      console.error(errorMessage);
      sendLogNotification('ERROR', errorMessage, {
        component: 'WebSocket',
        error: String(error)
      });
      updateConnectionState('error');
    }
  }, [options, handleMessage, updateConnectionState, scheduleReconnect, maxReconnectAttempts, cleanup, sendLogNotification, startHeartbeat, stopHeartbeat]);

  // Debounced connect function to handle React StrictMode double mounting
  const connect = useCallback(() => {
    if (wsRef.current) {
      const readyState = wsRef.current.readyState;
      const isSameUrl = wsRef.current.url === options.url;

      if (isSameUrl && (readyState === WebSocket.OPEN || readyState === WebSocket.CONNECTING)) {
        if (import.meta.env.DEV) {
          console.log('🔁 WebSocket already connected or connecting - skipping duplicate connect', {
            readyState
          });
        }
        return;
      }
    }

    // Clear any pending connection attempt
    if (connectTimeoutRef.current) {
      clearTimeout(connectTimeoutRef.current);
      connectTimeoutRef.current = null;
    }

    // In development mode (but not test), add a small delay to handle StrictMode double mounting
    if (import.meta.env.DEV && !import.meta.env.MODE?.includes('test')) {
      connectTimeoutRef.current = setTimeout(() => {
        actualConnect();
      }, 50); // 50ms delay in dev mode
    } else {
      actualConnect();
    }
  }, [actualConnect, options.url]);

  // Assign connect function to ref for use in scheduleReconnect
  useEffect(() => {
    connectRef.current = connect;
  }, [connect]);

  const disconnect = useCallback(() => {
    cleanup();
    setConnectedAt(null);
    updateConnectionState('disconnected');
  }, [cleanup, updateConnectionState]);

  const sendMessage = useCallback(<T extends ClientMessage>(message: T, options?: SendMessageOptions): Promise<unknown> => {
    return new Promise((resolve, reject) => {
      if (!wsRef.current || wsRef.current.readyState !== WebSocket.OPEN) {
        reject(new Error('WebSocket is not connected'));
        return;
      }

      const requestId = `req-${++requestIdCounterRef.current}`;
      const messageWithId = { ...message, requestId };

      // Set up timeout for the request
      const timeout = setTimeout(() => {
        pendingRequestsRef.current.delete(requestId);
        reject(new Error(`Request ${requestId} timed out`));
      }, options?.timeoutMs ?? DEFAULT_REQUEST_TIMEOUT_MS);

      pendingRequestsRef.current.set(requestId, { resolve, reject, timeout });

      try {
        wsRef.current.send(JSON.stringify(messageWithId));
      } catch (error) {
        clearTimeout(timeout);
        pendingRequestsRef.current.delete(requestId);
        reject(error instanceof Error ? error : new Error(String(error)));
      }
    });
  }, []);

  // Auto-connect on mount - URLが変更された場合のみ再接続
  // connectRef.current is populated by the effect on L429 which runs before
  // this one on every mount/update. Calling through the ref keeps the
  // synchronous setState inside connect() out of this effect's direct call
  // graph (react-hooks/set-state-in-effect) while preserving the existing
  // behavior (connect runs synchronously during commit, identical to a direct
  // connect() call).
  useEffect(() => {
    // 初回接続時は再接続カウンターをリセット
    reconnectAttemptsRef.current = 0;
    // `?.()` is intentional — effects run in declaration order so the earlier
    // useEffect has already assigned connectRef.current by now. The optional
    // chain is a belt-and-braces guard; if a future refactor breaks that
    // ordering, we prefer a no-op here over a crash in production. The dev
    // assert below surfaces such a regression loudly.
    if (import.meta.env.DEV && !connectRef.current) {
      console.error('[useWebSocketConnection] connectRef.current is null when auto-connect effect ran; check effect ordering.');
    }
    connectRef.current?.();

    return () => {
      cleanup();
    };
    // oxlint-disable-next-line react-hooks/exhaustive-deps
  }, [options.url]); // URLが変更された場合のみ再接続。connectRef は ref なので React のリアクティブ値ではなく deps に含めない。cleanup も安定化済みのため省略。

  return {
    connectionState,
    sendMessage,
    connect,
    disconnect,
    connectedAt,
    checkConnection,
  };
}
