import { redirect } from '@sveltejs/kit';

export const DEFAULT_PAGE_LIMIT = 40;
export const MAX_PAGE_LIMIT = 100;

export function parsePageParam(raw: string | null): number {
	const parsed = parseInt(raw ?? '1', 10);

	return Number.isFinite(parsed) && parsed > 0 ? parsed : 1;
}

export function parseLimitParam(raw: string | null): number {
	const parsed = parseInt(raw ?? String(DEFAULT_PAGE_LIMIT), 10);
	if (!Number.isFinite(parsed) || parsed === 0) return DEFAULT_PAGE_LIMIT;

	return Math.min(MAX_PAGE_LIMIT, Math.max(1, parsed));
}

// A list can shrink between visits; send the request to the last real page
// instead of rendering a false empty state.
export function redirectToLastPage(
	url: URL,
	param: string,
	requested: number,
	total: number,
	limit: number
): void {
	const last = Math.max(1, Math.ceil(total / limit));
	if (requested <= last) return;

	const params = new URLSearchParams(url.searchParams);
	params.set(param, String(last));

	redirect(307, `${url.pathname}?${params}`);
}
