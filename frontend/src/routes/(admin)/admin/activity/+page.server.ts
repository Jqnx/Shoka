import { error } from '@sveltejs/kit';
import type { PageServerLoad } from './$types';
import {
	ACTIVITY_CATEGORIES,
	ACTIVITY_RANGES,
	ACTIVITY_SEVERITIES,
	activityRangeSince,
	type ActivityCategory,
	type ActivityPage,
	type ActivityRange,
	type ActivitySeverity
} from '$lib/activity';
import { can } from '$lib/auth/permissions';

const PAGE_SIZE = 50;

function parseOption<T extends string>(raw: string | null, allowed: readonly T[]): T | null {
	return raw && (allowed as readonly string[]).includes(raw) ? (raw as T) : null;
}

export const load: PageServerLoad = async ({ fetch, locals, url }) => {
	if (!can(locals.user, { activity: ['read'] })) error(403, 'You cannot view the activity log.');

	const category = parseOption<ActivityCategory>(
		url.searchParams.get('category'),
		ACTIVITY_CATEGORIES
	);
	const severity = parseOption<ActivitySeverity>(
		url.searchParams.get('severity'),
		ACTIVITY_SEVERITIES
	);
	const range = parseOption<ActivityRange>(url.searchParams.get('range'), ACTIVITY_RANGES) ?? 'all';

	const requestedPage = Number(url.searchParams.get('page') ?? 1);
	const page = Number.isFinite(requestedPage) ? Math.max(1, Math.floor(requestedPage)) : 1;
	const offset = (page - 1) * PAGE_SIZE;

	const params = new URLSearchParams({
		limit: String(PAGE_SIZE),
		offset: String(offset)
	});
	if (category) params.set('category', category);
	if (severity) params.set('severity', severity);

	const since = activityRangeSince(range);
	if (since) params.set('since', since);

	const res = await fetch(`/api/admin/activity?${params}`);
	if (!res.ok) error(res.status, 'Failed to load the activity log.');

	const activity = (await res.json()) as ActivityPage;

	return {
		activity,
		filters: { category, severity, range },
		page
	};
};
