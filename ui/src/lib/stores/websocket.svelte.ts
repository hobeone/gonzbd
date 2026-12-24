import { SvelteSet } from 'svelte/reactivity';
import {
	reportDisconnect,
	reportSuccess,
	onReconnected,
	onAuthExpired
} from '#lib/stores/connection.svelte.js';

export interface WSEvent {
	event: string;
	speed?: number;
	remaining?: number;
	speed_limit?: number;
	bandwidth_max?: number;
	bandwidth_perc?: number;
	nzo_id?: string;
	tool?: string;
	line?: string;
	stage?: string;
	servers?: import('#lib/types.js').ServerSnapshot[];
}

type Handler = (event: WSEvent) => void;

class WebSocketStore {
	#socket: WebSocket | null = null;
	#handlers = new SvelteSet<Handler>();
	#isConnected = $state(false);

	get isConnected() {
		return this.#isConnected;
	}

	#connect() {
		if (this.#socket) return;

		const protocol = window.location.protocol === 'https:' ? 'wss:' : 'ws:';
		const url = `${protocol}//${window.location.host}/api/ws`;

		this.#socket = new WebSocket(url);

		this.#socket.onopen = () => {
			this.#isConnected = true;
			reportSuccess();
		};

		this.#socket.onmessage = (event) => {
			if (typeof event.data !== 'string') {
				console.error('Ignoring non-text WS event:', typeof event.data);
				return;
			}
			try {
				const data = JSON.parse(event.data) as WSEvent;
				this.#handlers.forEach((h) => h(data));
			} catch (e) {
				console.error('Failed to parse WS event:', e);
			}
		};

		this.#socket.onclose = () => {
			this.#isConnected = false;
			this.#socket = null;
			// ConnectionStore owns reconnection timing — we just report
			// the disconnect and wait for reconnect() to be called.
			reportDisconnect('WebSocket disconnected');
		};

		this.#socket.onerror = (err) => {
			console.error('WebSocket error:', err);
			this.#socket?.close();
		};
	}

	/**
	 * Re-establish the WebSocket connection. Called by ConnectionStore
	 * when the health probe succeeds, or on initial subscribe.
	 */
	reconnect() {
		if (this.#socket) {
			this.#socket.close();
			this.#socket = null;
		}
		if (this.#handlers.size > 0) {
			this.#connect();
		}
	}

	/**
	 * Close the active socket without reporting a transient disconnect
	 * (e.g. when authentication has expired and the page is redirecting).
	 */
	disconnect() {
		if (this.#socket) {
			this.#socket.onclose = null;
			this.#socket.onerror = null;
			this.#socket.close();
			this.#socket = null;
		}
		this.#isConnected = false;
	}

	subscribe(handler: Handler) {
		this.#handlers.add(handler);
		if (!this.#socket) this.#connect();
		return () => {
			this.#handlers.delete(handler);
			if (this.#handlers.size === 0) {
				this.#socket?.close();
				this.#socket = null;
			}
		};
	}
}

const store = new WebSocketStore();

// Register with ConnectionStore: when connectivity is restored,
// re-establish the WebSocket; when auth expires, tear it down.
onReconnected(() => store.reconnect());
onAuthExpired(() => store.disconnect());

// Exported wrapper functions to maintain API compatibility with components
export const subscribeWS = (handler: Handler) => store.subscribe(handler);
export const getWSStatus = () => store.isConnected;
