import { type ClassValue, clsx } from 'clsx';
import { twMerge } from 'tailwind-merge';

export function getCookie(name: string): string | null {
	const value = `; ${document.cookie}`;
	const parts = value.split(`; ${name}=`);
	if (parts.length === 2) return parts.pop()?.split(';').shift() ?? null;
	return null;
}

export function formatSpeed(bps: number): string {
	if (bps < 1024) return `${Math.round(bps)} B/s`;
	if (bps < 1024 * 1024) return `${(bps / 1024).toFixed(1)} KB/s`;
	return `${(bps / (1024 * 1024)).toFixed(1)} MB/s`;
}

export function formatSize(bytes: number): string {
	if (bytes < 1024) return `${bytes} B`;
	if (bytes < 1024 * 1024) return `${(bytes / 1024).toFixed(1)} KB`;
	if (bytes < 1024 * 1024 * 1024) return `${(bytes / (1024 * 1024)).toFixed(1)} MB`;
	return `${(bytes / (1024 * 1024 * 1024)).toFixed(2)} GB`;
}

/**
 * Format a non-negative whole-second duration as a compact ETA string.
 * Examples: 45 → "45s", 130 → "2m 10s", 7320 → "2h 2m".
 * Returns "" for zero or negative input so callers render nothing when
 * ETA is unknown.
 */
export function formatETA(seconds: number): string {
	if (!seconds || seconds < 0) return '';
	if (seconds < 60) return `${Math.floor(seconds)}s`;
	if (seconds < 3600) {
		const m = Math.floor(seconds / 60);
		const s = Math.floor(seconds % 60);
		return s > 0 ? `${m}m ${s}s` : `${m}m`;
	}
	const h = Math.floor(seconds / 3600);
	const m = Math.floor((seconds % 3600) / 60);
	return m > 0 ? `${h}h ${m}m` : `${h}h`;
}

/**
 * Format an RFC 3339 timestamp from the backend in the viewer's local time.
 * Returns "" for an empty value, and the raw string when it does not parse.
 */
export function formatTimestamp(iso: string | undefined): string {
	if (!iso) return '';
	const d = new Date(iso);
	return Number.isNaN(d.getTime()) ? iso : d.toLocaleString();
}

/** GitHub URL for a commit of the upstream repository. */
export function commitUrl(commit: string): string {
	return `https://github.com/hobeone/gonzbd/commit/${encodeURIComponent(commit)}`;
}

/** The one rendering of a commit: "abc1234" or "abc1234 (modified)"; "" when absent. */
export function formatCommit(commit: string, dirty: boolean): string {
	if (!commit) return '';
	return dirty ? `${commit} (modified)` : commit;
}

/** Compact build label for the footer: "v1.2.3 · abc1234 (modified)". */
export function formatBuildLabel(version: string, commit: string, dirty: boolean): string {
	return [version, formatCommit(commit, dirty)].filter(Boolean).join(' · ');
}

export function cn(...inputs: ClassValue[]) {
	return twMerge(clsx(inputs));
}

export type WithElementRef<T> = T & { ref?: HTMLElement | null };

export type WithoutChildrenOrChild<T> = Omit<T, 'children' | 'child'>;

export type WithoutChild<T> = Omit<T, 'child'>;

/**
 * Build RequestInit for same-origin API calls so forward-auth proxies
 * (Tinyauth, Authelia, Authentik, oauth2-proxy, etc.) never cause a
 * cross-origin 302 CORS TypeError:
 *  - `redirect: 'manual'` resolves 3xx redirects as `type === 'opaqueredirect'`
 *    instead of following them across origins.
 *  - `Accept: application/json` signals API intent so proxies that negotiate
 *    content return 401 instead of an HTML redirect.
 */
export function apiFetchOptions(init?: RequestInit): RequestInit {
	const headers = new Headers(init?.headers);
	if (!headers.has('Accept')) {
		headers.set('Accept', 'application/json');
	}
	return {
		...init,
		redirect: 'manual',
		headers
	};
}

/**
 * Detect whether a fetch Response to a JSON API endpoint indicates an expired
 * authentication session:
 *  - `opaqueredirect`: a 3xx redirect intercepted under `redirect: 'manual'`
 *  - `401`: proxy API rejection or GoNZBD stale ephemeral session cookie
 *  - `200 text/html`: proxy served a login page inline instead of JSON
 */
export function isAuthExpiredResponse(res: Response | null | undefined): boolean {
	if (!res) return false;
	if (res.type === 'opaqueredirect') return true;
	if (res.status === 401) return true;
	const contentType = res.headers?.get?.('content-type')?.toLowerCase() ?? '';
	if (res.ok && contentType.includes('text/html')) return true;
	return false;
}

