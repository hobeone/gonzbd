import { describe, it, expect, vi, beforeEach } from 'vitest';
import {
	formatSpeed,
	formatSize,
	getCookie,
	formatTimestamp,
	formatCommit,
	commitUrl,
	formatBuildLabel,
	apiFetchOptions,
	isAuthExpiredResponse
} from './utils';

describe('build info helpers', () => {
	it('formatTimestamp renders local time, hides absent values, passes through junk', () => {
		expect(formatTimestamp('2026-05-01T10:00:00Z')).toBe(
			new Date('2026-05-01T10:00:00Z').toLocaleString()
		);
		expect(formatTimestamp('')).toBe('');
		expect(formatTimestamp(undefined)).toBe('');
		expect(formatTimestamp('not a date')).toBe('not a date');
	});

	it('formatCommit is the one spelling of commit plus modified flag', () => {
		expect(formatCommit('abc1234', false)).toBe('abc1234');
		expect(formatCommit('abc1234', true)).toBe('abc1234 (modified)');
		expect(formatCommit('', true)).toBe('');
	});

	it('commitUrl points at the upstream commit page', () => {
		expect(commitUrl('abc1234')).toBe('https://github.com/hobeone/gonzbd/commit/abc1234');
	});

	it('formatBuildLabel combines version, commit and modified flag', () => {
		expect(formatBuildLabel('v1', 'abc1234', false)).toBe('v1 · abc1234');
		expect(formatBuildLabel('v1', 'abc1234', true)).toBe('v1 · abc1234 (modified)');
		expect(formatBuildLabel('dev', '', true)).toBe('dev');
	});
});

describe('formatSpeed', () => {
	it('formats zero bytes', () => {
		expect(formatSpeed(0)).toBe('0 B/s');
	});

	it('formats bytes below 1 KB', () => {
		expect(formatSpeed(512)).toBe('512 B/s');
	});

	it('rounds fractional bytes', () => {
		expect(formatSpeed(1023.7)).toBe('1024 B/s');
	});

	it('formats exactly 1 KB', () => {
		expect(formatSpeed(1024)).toBe('1.0 KB/s');
	});

	it('formats KB range', () => {
		expect(formatSpeed(1536)).toBe('1.5 KB/s');
	});

	it('formats exactly 1 MB', () => {
		expect(formatSpeed(1048576)).toBe('1.0 MB/s');
	});

	it('formats MB range', () => {
		expect(formatSpeed(5 * 1024 * 1024)).toBe('5.0 MB/s');
	});

	it('formats large MB values', () => {
		expect(formatSpeed(100 * 1024 * 1024)).toBe('100.0 MB/s');
	});
});

describe('formatSize', () => {
	it('formats zero bytes', () => {
		expect(formatSize(0)).toBe('0 B');
	});

	it('formats bytes below 1 KB', () => {
		expect(formatSize(500)).toBe('500 B');
	});

	it('formats exactly 1 KB', () => {
		expect(formatSize(1024)).toBe('1.0 KB');
	});

	it('formats KB range', () => {
		expect(formatSize(1536)).toBe('1.5 KB');
	});

	it('formats exactly 1 MB', () => {
		expect(formatSize(1024 * 1024)).toBe('1.0 MB');
	});

	it('formats MB range', () => {
		expect(formatSize(500 * 1024 * 1024)).toBe('500.0 MB');
	});

	it('formats exactly 1 GB', () => {
		expect(formatSize(1073741824)).toBe('1.00 GB');
	});

	it('formats GB range', () => {
		expect(formatSize(2.5 * 1024 * 1024 * 1024)).toBe('2.50 GB');
	});
});

describe('getCookie', () => {
	beforeEach(() => {
		// Reset document.cookie mock
		Object.defineProperty(document, 'cookie', {
			writable: true,
			value: ''
		});
	});

	it('returns value when cookie exists', () => {
		document.cookie = 'gonzbd_apikey=abc123';
		expect(getCookie('gonzbd_apikey')).toBe('abc123');
	});

	it('returns null when cookie does not exist', () => {
		document.cookie = 'other=value';
		expect(getCookie('gonzbd_apikey')).toBeNull();
	});

	it('returns null when no cookies exist', () => {
		document.cookie = '';
		expect(getCookie('gonzbd_apikey')).toBeNull();
	});

	it('handles multiple cookies correctly', () => {
		document.cookie = 'first=one; gonzbd_apikey=abc123; third=three';
		expect(getCookie('gonzbd_apikey')).toBe('abc123');
	});

	it('handles cookie value containing equals sign', () => {
		document.cookie = 'token=abc=def=ghi';
		expect(getCookie('token')).toBe('abc=def=ghi');
	});

	it('does not match partial cookie names', () => {
		document.cookie = 'my_gonzbd_apikey=wrong';
		expect(getCookie('gonzbd_apikey')).toBeNull();
	});
});

describe('apiFetchOptions', () => {
	it('sets redirect: manual and Accept: application/json by default', () => {
		const opts = apiFetchOptions();
		expect(opts.redirect).toBe('manual');
		expect(new Headers(opts.headers).get('Accept')).toBe('application/json');
	});

	it('preserves caller method, body, and custom headers while enforcing redirect: manual', () => {
		const form = new FormData();
		const opts = apiFetchOptions({
			method: 'POST',
			body: form,
			headers: { 'X-Custom': '1' }
		});
		expect(opts.method).toBe('POST');
		expect(opts.body).toBe(form);
		expect(opts.redirect).toBe('manual');
		const headers = new Headers(opts.headers);
		expect(headers.get('Accept')).toBe('application/json');
		expect(headers.get('X-Custom')).toBe('1');
	});

	it('preserves explicit Accept header when provided', () => {
		const opts = apiFetchOptions({ headers: { Accept: 'text/plain' } });
		expect(new Headers(opts.headers).get('Accept')).toBe('text/plain');
	});
});

describe('isAuthExpiredResponse', () => {
	it('returns true for opaqueredirect responses', () => {
		expect(
			isAuthExpiredResponse({ type: 'opaqueredirect', status: 0, ok: false } as Response)
		).toBe(true);
	});

	it('returns true for 401 Unauthorized responses', () => {
		expect(isAuthExpiredResponse({ type: 'basic', status: 401, ok: false } as Response)).toBe(true);
	});

	it('returns true for 200 OK text/html responses (inline login page)', () => {
		const res = {
			type: 'basic',
			status: 200,
			ok: true,
			headers: new Headers({ 'Content-Type': 'text/html; charset=utf-8' })
		} as unknown as Response;
		expect(isAuthExpiredResponse(res)).toBe(true);
	});

	it('returns false for normal 200 JSON responses and 403/500 errors', () => {
		const okJson = {
			type: 'basic',
			status: 200,
			ok: true,
			headers: new Headers({ 'Content-Type': 'application/json' })
		} as unknown as Response;
		expect(isAuthExpiredResponse(okJson)).toBe(false);
		expect(isAuthExpiredResponse({ type: 'basic', status: 403, ok: false } as Response)).toBe(
			false
		);
		expect(isAuthExpiredResponse({ type: 'basic', status: 500, ok: false } as Response)).toBe(
			false
		);
		expect(isAuthExpiredResponse(null)).toBe(false);
	});
});
