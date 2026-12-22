import type { Handle } from '@sveltejs/kit';
import { sequence } from '@sveltejs/kit/hooks';
import { building } from '$app/environment';
import { auth } from '$lib/server/auth';
import { svelteKitHandler } from 'better-auth/svelte-kit';
import { resolveTheme } from '$lib/server/themes';
import { serializeThemeCss } from '$lib/themes/css';
import { isSignupEnabled } from '$lib/server/instance-settings';

const BACKEND = 'http://localhost:8080';
const MAX_NON_RESTORE_BODY_BYTES = 3 * 1024 * 1024;
const RESTORE_UPLOAD_PATH = '/api/admin/backups/restore';

function bodyTooLargeResponse(pathname: string): Response {
	const payload = pathname.startsWith('/api/')
		? { code: 'payload_too_large', message: 'request body too large' }
		: { type: 'error', status: 413, error: { message: 'request body too large' } };

	return new Response(JSON.stringify(payload), {
		status: 413,
		headers: { 'content-type': 'application/json' }
	});
}

async function readLimitedRequestBody(
	request: Request,
	limit: number
): Promise<{ body: ArrayBuffer | null; tooLarge: boolean }> {
	const lengthHeader = request.headers.get('content-length');

	if (lengthHeader !== null) {
		const declaredLength = Number(lengthHeader);

		if (Number.isFinite(declaredLength) && declaredLength > limit) {
			return { body: null, tooLarge: true };
		}
	}

	if (!request.body) return { body: null, tooLarge: false };

	const reader = request.body.getReader();
	const chunks: Uint8Array[] = [];
	let total = 0;

	try {
		for (;;) {
			const { done, value } = await reader.read();

			if (done) break;

			total += value.byteLength;

			if (total > limit) {
				return { body: null, tooLarge: true };
			}

			chunks.push(value);
		}
	} finally {
		reader.releaseLock();
	}

	const body = new Uint8Array(total);
	let offset = 0;

	for (const chunk of chunks) {
		body.set(chunk, offset);
		offset += chunk.byteLength;
	}

	return { body: body.buffer, tooLarge: false };
}

// Every /api/* request (except /api/auth/*) and the Go Swagger docs under
// /docs are proxied to the Go backend. Any frontend-only endpoint must NOT
// live under those prefixes - use a form action instead.
const handleProxy: Handle = async ({ event, resolve }) => {
	const { pathname } = event.url;

	// Adapter-node's BODY_SIZE_LIMIT is sized for backup restore uploads, so
	// keep the historical 3 MiB limit on every other mutating request. Read
	// through the stream so absent/lying Content-Length cannot bypass it.
	if (!['GET', 'HEAD'].includes(event.request.method) && pathname !== RESTORE_UPLOAD_PATH) {
		const { body, tooLarge } = await readLimitedRequestBody(
			event.request,
			MAX_NON_RESTORE_BODY_BYTES
		);

		if (tooLarge) return bodyTooLargeResponse(pathname);

		if (body !== null) {
			const headers = new Headers(event.request.headers);
			headers.delete('transfer-encoding');
			headers.set('content-length', String(body.byteLength));
			event.request = new Request(event.request, { headers, body });
		}
	}

	// SvelteKit strips trailing slashes before hooks run, so redirect straight
	// to index.html rather than /docs/ (which would normalize back to /docs).
	if (pathname === '/docs') {
		return new Response(null, {
			status: 308,
			headers: { location: `/docs/index.html${event.url.search}` }
		});
	}

	const isApi = pathname.startsWith('/api/') && !pathname.startsWith('/api/auth/');

	if (isApi || pathname.startsWith('/docs/')) {
		const url = new URL(pathname + event.url.search, BACKEND);
		const headers = new Headers(event.request.headers);
		headers.delete('host');
		headers.delete('transfer-encoding');

		const response = await fetch(url, {
			method: event.request.method,
			headers,
			body: ['GET', 'HEAD'].includes(event.request.method) ? null : event.request.body,
			// @ts-expect-error duplex is required for streaming request bodies in Node
			duplex: 'half'
		});

		return new Response(response.body, {
			status: response.status,
			statusText: response.statusText,
			headers: response.headers
		});
	}

	return resolve(event);
};

const handleAuth: Handle = async ({ event, resolve }) => {
	const session = await auth.api.getSession({ headers: event.request.headers });
	if (session) {
		event.locals.session = session.session;
		event.locals.user = session.user;
	}
	return resolve(event);
};

// better-auth's public sign-up endpoint bypasses page loads/actions, so the
// DB toggle has to gate the HTTP path itself. /setup bootstrap is unaffected:
// it calls auth.api.signUpEmail server-side, not this endpoint.
const handleSignupGate: Handle = async ({ event, resolve }) => {
	if (
		event.url.pathname.startsWith('/api/auth/sign-up') &&
		event.request.method === 'POST' &&
		!(await isSignupEnabled())
	) {
		return new Response(JSON.stringify({ error: 'Sign-ups are disabled' }), {
			status: 403,
			headers: { 'content-type': 'application/json' }
		});
	}
	return resolve(event);
};

// Resolve the active theme (needs locals.user, set by handleAuth) and inject
// its CSS before the first byte. better-auth's svelteKitHandler calls
// resolve(event) itself with no options, so wrapping resolve is how we pass
// transformPageChunk through it.
const handleTheme: Handle = async ({ event, resolve }) => {
	const active = await resolveTheme(event.locals.user?.id, event.cookies);
	event.locals.theme = active;

	const style = serializeThemeCss(active.tokens);
	const htmlClass = active.appearance === 'dark' ? 'dark' : '';

	const themedResolve: typeof resolve = (ev) =>
		resolve(ev, {
			// Runs per streamed chunk, not once per document - guard it.
			transformPageChunk: ({ html }) =>
				html.includes('%shoka.')
					? html
							.replace('%shoka.style%', style)
							.replace('%shoka.class%', htmlClass)
							.replace('%shoka.scheme%', active.appearance)
					: html
		});

	return svelteKitHandler({ event, resolve: themedResolve, auth, building });
};

export const handle = sequence(handleProxy, handleAuth, handleSignupGate, handleTheme);
