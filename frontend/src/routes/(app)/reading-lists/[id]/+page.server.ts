import { error, fail, redirect } from '@sveltejs/kit';
import type { Actions, PageServerLoad } from './$types';
import { errorMessage } from '$lib/server/api';
import type { ArchiveListResponse, ReadingList } from '$lib/types';

const DEFAULT_LIMIT = 40;
const MAX_LIMIT = 100;

function pageParam(raw: string | null): number {
	const parsed = parseInt(raw ?? '1', 10);

	return Number.isFinite(parsed) && parsed > 0 ? parsed : 1;
}

// The list can shrink (removing its last archive, or losing access to a
// library) between visits; send the request to the last real page instead of
// rendering a false empty state.
function redirectToLastPage(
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

export const load: PageServerLoad = async ({ fetch, params, url }) => {
	const page = pageParam(url.searchParams.get('page'));
	const limit = Math.min(
		MAX_LIMIT,
		Math.max(1, parseInt(url.searchParams.get('limit') ?? String(DEFAULT_LIMIT)) || DEFAULT_LIMIT)
	);

	const [listRes, archivesRes] = await Promise.all([
		fetch(`/api/reading-lists/${params.id}`),
		fetch(`/api/reading-lists/${params.id}/archives?page=${page}&limit=${limit}`)
	]);

	if (listRes.status === 404) error(404, 'Reading list not found');
	if (!listRes.ok) error(500, 'Failed to load reading list');

	const list: ReadingList = await listRes.json();
	const archivesData: ArchiveListResponse = archivesRes.ok
		? await archivesRes.json()
		: { items: [], total: 0, page, limit };

	const total = Number(archivesData.total);
	redirectToLastPage(url, 'page', page, total, limit);

	return {
		list,
		archives: archivesData.items ?? [],
		total,
		page,
		limit
	};
};

export const actions: Actions = {
	rename: async ({ request, fetch, params }) => {
		const form = await request.formData();
		const name = String(form.get('name') ?? '').trim();
		if (!name) return fail(400, { action: 'rename' as const, error: 'List name is required.' });

		const res = await fetch(`/api/reading-lists/${params.id}`, {
			method: 'PATCH',
			headers: { 'content-type': 'application/json' },
			body: JSON.stringify({ name })
		});

		if (!res.ok) {
			return fail(res.status, {
				action: 'rename' as const,
				error: await errorMessage(res, 'Failed to rename reading list.')
			});
		}

		return { action: 'rename' as const, success: true };
	},

	delete: async ({ fetch, params }) => {
		const res = await fetch(`/api/reading-lists/${params.id}`, { method: 'DELETE' });

		if (!res.ok) {
			return fail(res.status, {
				action: 'delete' as const,
				error: await errorMessage(res, 'Failed to delete reading list.')
			});
		}

		redirect(303, '/reading-lists');
	}
};
