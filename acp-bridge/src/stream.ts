/**
 * Project WebSocket (backend-go websocket.go): `GET /ws?project_id=…&ticket=…`.
 *
 * `/ws` validates a Better Auth session when an Authorization header is sent,
 * so an `ork_` key there is rejected. The bridge instead mints a 60-second HMAC
 * ticket with the API key (`POST /api/v1/ws/ticket`) and connects WITHOUT an
 * Authorization header, which takes the ticket path in WebSocketAuth.
 * Broadcasts are filtered server-side by the conversation audience
 * (stream_audience.go), so the bridge only ever receives what the user may see.
 */
import WebSocket from 'ws';
import { userIdFromTicket, type OrchestraiApi } from './api.js';
import type { Logger } from './log.js';
import { errorMessage } from './log.js';

export interface WsEnvelope {
  type: string;
  run_id?: string;
  project_id?: string;
  data?: Record<string, unknown> | null;
  timestamp?: string;
}

export type WsListener = (msg: WsEnvelope) => void;

export interface WebSocketLike {
  on(event: 'open', cb: () => void): void;
  on(event: 'message', cb: (data: WebSocket.RawData) => void): void;
  on(event: 'close', cb: (code: number, reason: Buffer) => void): void;
  on(event: 'error', cb: (err: Error) => void): void;
  on(event: 'pong', cb: () => void): void;
  off?(event: string, cb: (...args: any[]) => void): void;
  removeListener?(event: string, cb: (...args: any[]) => void): void;
  ping?(): void;
  terminate?(): void;
  send(data: string): void;
  close(code?: number, reason?: string): void;
  readonly readyState: number;
}

export type WebSocketFactory = (url: string, headers: Record<string, string>) => WebSocketLike;

const defaultFactory: WebSocketFactory = (url, headers) =>
  new WebSocket(url, { headers, handshakeTimeout: 15_000, maxPayload: 4 * 1024 * 1024 });

const HEARTBEAT_MS = 25_000;
const LIVENESS_TIMEOUT_MS = HEARTBEAT_MS * 2 + 10_000;
const MAX_BACKOFF_MS = 30_000;

export class ProjectStream {
  private socket: WebSocketLike | null = null;
  private detachSocket: (() => void) | null = null;
  private lastActivityAt = 0;
  private listeners = new Set<WsListener>();
  private stateListeners = new Set<(connected: boolean) => void>();
  private closed = false;
  private connecting = false;
  private attempt = 0;
  private heartbeat: NodeJS.Timeout | null = null;
  private reconnectTimer: NodeJS.Timeout | null = null;
  private readyPromise: Promise<void> | null = null;
  private resolveReady: (() => void) | null = null;
  private rejectReady: ((err: Error) => void) | null = null;
  private _userId: string | null = null;
  private _connected = false;

  constructor(
    readonly projectId: string,
    private readonly api: OrchestraiApi,
    private readonly log: Logger,
    private readonly userAgent: string,
    private readonly factory: WebSocketFactory = defaultFactory,
    private readonly onPermanentClose?: () => void,
  ) {}

  get isClosed(): boolean {
    return this.closed;
  }

  get userId(): string | null {
    return this._userId;
  }

  get connected(): boolean {
    return this._connected;
  }

  subscribe(listener: WsListener): () => void {
    this.listeners.add(listener);
    return () => this.listeners.delete(listener);
  }

  onConnectionChange(listener: (connected: boolean) => void): () => void {
    this.stateListeners.add(listener);
    return () => this.stateListeners.delete(listener);
  }

  /** Resolves once the socket is open (or reconnected), rejects on permanent close/auth failure. */
  start(): Promise<void> {
    if (this._connected) return Promise.resolve();
    if (this.closed) return Promise.reject(new Error(`WebSocket stream for project ${this.projectId} is closed`));
    if (!this.readyPromise) {
      this.readyPromise = new Promise<void>((resolve, reject) => {
        this.resolveReady = resolve;
        this.rejectReady = reject;
      });
      if (!this.connecting && !this.reconnectTimer && !this.socket) {
        this.connect().catch((err) => {
          const status = (err as { status?: number } | null)?.status;
          if (status === 401 || status === 403) {
            this.log.warn(`ws auth rejected (${status}) for project ${this.projectId}; stopping reconnects`);
            this.markPermanentlyClosed(`WebSocket auth rejected (${status}) for project ${this.projectId}`);
            return;
          }
          const error = err instanceof Error ? err : new Error(String(err));
          this.log.warn(`ws connect failed for project ${this.projectId}: ${error.message}; scheduling reconnect`);
          this.rejectPending(error);
          this.scheduleReconnect();
        });
      }
    }
    return this.readyPromise;
  }

  private resolvePending(): void {
    const resolve = this.resolveReady;
    this.resolveReady = null;
    this.rejectReady = null;
    resolve?.();
  }

  private rejectPending(err: Error): void {
    const reject = this.rejectReady;
    this.resolveReady = null;
    this.rejectReady = null;
    this.readyPromise = null;
    reject?.(err);
  }

  private markPermanentlyClosed(reason: string): void {
    if (this.closed) return;
    this.closed = true;
    this.stopHeartbeat();
    if (this.reconnectTimer) {
      clearTimeout(this.reconnectTimer);
      this.reconnectTimer = null;
    }
    this.onPermanentClose?.();
    this.rejectPending(new Error(reason));
  }

  private wsUrl(ticket: string): string {
    const url = new URL(this.api.apiUrl);
    url.protocol = url.protocol === 'https:' ? 'wss:' : 'ws:';
    url.pathname = `${url.pathname.replace(/\/$/, '')}/ws`;
    url.search = '';
    url.searchParams.set('project_id', this.projectId);
    url.searchParams.set('ticket', ticket);
    return url.toString();
  }

  private async connect(): Promise<void> {
    if (this.closed || this.connecting) return;
    this.connecting = true;
    let ticket: string;
    try {
      ({ ticket } = await this.api.createWsTicket());
    } finally {
      this.connecting = false;
    }
    this._userId = userIdFromTicket(ticket) ?? this._userId;
    if (this.closed) return;
    // No Authorization header on purpose (see module comment).
    const socket = this.factory(this.wsUrl(ticket), { 'User-Agent': this.userAgent });
    this.socket = socket;
    const onOpen = () => {
      if (this.socket !== socket || this.closed) return;
      this.attempt = 0;
      this._connected = true;
      this.lastActivityAt = Date.now();
      this.log.debug(`ws connected for project ${this.projectId}`);
      this.startHeartbeat();
      for (const l of this.stateListeners) l(true);
      this.resolvePending();
    };
    const onPong = () => {
      if (this.socket !== socket || this.closed) return;
      this.lastActivityAt = Date.now();
    };
    const onMessage = (raw: WebSocket.RawData) => {
      if (this.socket !== socket || this.closed) return;
      this.lastActivityAt = Date.now();
      let msg: WsEnvelope;
      try {
        msg = JSON.parse(raw.toString()) as WsEnvelope;
      } catch {
        return;
      }
      if (!msg || typeof msg.type !== 'string') return;
      for (const l of this.listeners) {
        try {
          l(msg);
        } catch (err) {
          this.log.error(`ws listener failed: ${errorMessage(err)}`);
        }
      }
    };
    const onError = (err: Error) => {
      this.log.debug(`ws error for project ${this.projectId}: ${err.message}`);
    };
    const detach = () => {
      const remove = socket.off?.bind(socket) ?? socket.removeListener?.bind(socket);
      if (!remove) return;
      remove('open', onOpen);
      remove('pong', onPong);
      remove('message', onMessage);
      remove('close', onClose);
      remove('error', onError);
      // Keep a no-op error listener so late socket errors during teardown do not crash Node.
      socket.on('error', () => undefined);
    };
    const onClose = (code: number) => {
      detach();
      if (this.detachSocket === detach) this.detachSocket = null;
      this.stopHeartbeat();
      const wasConnected = this._connected;
      this._connected = false;
      if (this.socket === socket) this.socket = null;
      if (wasConnected) {
        // Clear resolved readyPromise so subsequent waitForStream() calls wait for reconnection.
        this.readyPromise = null;
        for (const l of this.stateListeners) l(false);
      }
      if (this.closed) return;
      if (code === 4401 || code === 4403) {
        this.log.warn(`ws rejected (${code}) for project ${this.projectId}; stopping reconnects`);
        this.markPermanentlyClosed(`WebSocket authentication rejected (${code}) for project ${this.projectId}`);
        return;
      }
      this.log.debug(`ws closed (${code}) for project ${this.projectId}; reconnecting`);
      this.scheduleReconnect();
    };
    this.detachSocket = detach;
    socket.on('open', onOpen);
    socket.on('pong', onPong);
    socket.on('message', onMessage);
    socket.on('error', onError);
    socket.on('close', onClose);
  }

  private scheduleReconnect(): void {
    if (this.closed || this.reconnectTimer) return;
    const delay = Math.min(MAX_BACKOFF_MS, 500 * 2 ** this.attempt) + Math.floor(Math.random() * 250);
    this.attempt += 1;
    this.reconnectTimer = setTimeout(() => {
      this.reconnectTimer = null;
      this.connect().catch((err) => {
        const status = (err as { status?: number } | null)?.status;
        if (status === 401 || status === 403) {
          this.log.warn(`ws auth rejected (${status}) for project ${this.projectId}; stopping reconnects`);
          this.markPermanentlyClosed(`WebSocket auth rejected (${status}) for project ${this.projectId}`);
          return;
        }
        this.log.warn(`ws reconnect failed for project ${this.projectId}: ${errorMessage(err)}`);
        this.scheduleReconnect();
      });
    }, delay);
    this.reconnectTimer.unref?.();
  }

  private startHeartbeat(): void {
    this.stopHeartbeat();
    this.heartbeat = setInterval(() => {
      const socket = this.socket;
      if (!socket || socket.readyState !== WebSocket.OPEN) return;
      if (typeof socket.ping === 'function' && this.lastActivityAt > 0 && Date.now() - this.lastActivityAt > LIVENESS_TIMEOUT_MS) {
        this.log.warn(`ws liveness timeout for project ${this.projectId}; reconnecting`);
        try {
          if (socket.terminate) socket.terminate();
          else socket.close(4000, 'liveness timeout');
        } catch {
          // ignore
        }
        return;
      }
      try {
        socket.send(JSON.stringify({ type: 'heartbeat' }));
        socket.ping?.();
      } catch (err) {
        this.log.debug(`ws heartbeat failed: ${errorMessage(err)}`);
      }
    }, HEARTBEAT_MS);
    this.heartbeat.unref?.();
  }

  private stopHeartbeat(): void {
    if (this.heartbeat) clearInterval(this.heartbeat);
    this.heartbeat = null;
  }

  close(): void {
    const wasClosed = this.closed;
    this.closed = true;
    this._connected = false;
    this.stopHeartbeat();
    if (this.reconnectTimer) clearTimeout(this.reconnectTimer);
    this.reconnectTimer = null;
    const socket = this.socket;
    this.socket = null;
    this.detachSocket?.();
    this.detachSocket = null;
    if (socket) {
      try {
        if (socket.readyState === WebSocket.CONNECTING && socket.terminate) {
          socket.terminate();
        } else {
          socket.close(1000, 'bridge closing');
        }
      } catch {
        // ignore errors during close
      }
    }
    this.listeners.clear();
    this.stateListeners.clear();
    if (!wasClosed) {
      this.onPermanentClose?.();
    }
    this.rejectPending(new Error(`WebSocket stream for project ${this.projectId} closed`));
  }
}

/** One socket per project, shared by every ACP session on it. */
export class StreamHub {
  private streams = new Map<string, { stream: ProjectStream; refs: number }>();

  constructor(
    private readonly api: OrchestraiApi,
    private readonly log: Logger,
    private readonly userAgent: string,
    private readonly factory?: WebSocketFactory,
  ) {}

  acquire(projectId: string): ProjectStream {
    const existing = this.streams.get(projectId);
    if (existing && !existing.stream.isClosed) {
      existing.refs += 1;
      return existing.stream;
    }
    if (existing) {
      this.streams.delete(projectId);
    }
    let stream: ProjectStream;
    stream = new ProjectStream(projectId, this.api, this.log, this.userAgent, this.factory, () => {
      const current = this.streams.get(projectId);
      if (current?.stream === stream) {
        this.streams.delete(projectId);
      }
    });
    this.streams.set(projectId, { stream, refs: 1 });
    return stream;
  }

  release(projectId: string, stream?: ProjectStream): void {
    const entry = this.streams.get(projectId);
    if (!entry) return;
    if (stream && entry.stream !== stream) return;
    entry.refs -= 1;
    if (entry.refs <= 0) {
      entry.stream.close();
      this.streams.delete(projectId);
    }
  }

  closeAll(): void {
    for (const { stream } of this.streams.values()) stream.close();
    this.streams.clear();
  }
}
