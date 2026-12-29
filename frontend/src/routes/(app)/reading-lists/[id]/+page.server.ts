import { error, fail, redirect } from '@sveltejs/kit';
import type { Actions, PageServerLoad } from './$types';
import { errorMessage, jsonOr } from '$lib/server/api';
import type { ArchiveListResponse, ImagesetListResponse, ReadingList } from '$lib/types';
import { parseLimitParam, parsePageParam, redirectToLastPage } from '$lib/server/pagination';

export const load: PageServerLoad = async ({ fetch, params, url }) => {
	const page = parsePageParam(url.searchParams.get('page'));
	const limit = parseLimitParam(url.searchParams.get('limit'));

	const [listRes, archivesRes, imagesetsRes] = await Promise.all([
		fetch(`/api/reading-lists/${params.id}`),
		fetch(`/api/reading-lists/${params.id}/archives?page=${page}&limit=${limit}`),
		fetch(`/api/reading-lists/${params.id}/imagesets?page=${page}&limit=${limit}`)
	]);

	if (listRes.status === 404) error(404, 'Reading list not found');
	if (!listRes.ok) error(500, 'Failed to load reading list');

	const list: ReadingList = await listRes.json();
	const archivesData = await jsonOr<ArchiveListResponse>(archivesRes, {
		items: [],
		total: 0,
		page,
		limit
	});
	const imagesetsData = await jsonOr<ImagesetListResponse>(imagesetsRes, {
		items: [],
		total: 0,
		page,
		limit
	});

	const total = Number(archivesData.total);
	const imagesetTotal = Number(imagesetsData.total);
	redirectToLastPage(url, 'page', page, Math.max(total, imagesetTotal), limit);

	return {
		list,
		archives: archivesData.items ?? [],
		total,
		imagesets: imagesetsData.items ?? [],
		imagesetTotal,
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
