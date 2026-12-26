import { error, fail } from '@sveltejs/kit';
import type { Actions, PageServerLoad } from './$types';
import { errorMessage } from '$lib/server/api';
import type { ReadingListCollection } from '$lib/types';

export const load: PageServerLoad = async ({ fetch }) => {
	const res = await fetch('/api/reading-lists');
	if (!res.ok) error(500, 'Failed to load reading lists');

	const data: ReadingListCollection = await res.json();

	return { lists: data.items ?? [] };
};

export const actions: Actions = {
	create: async ({ request, fetch }) => {
		const form = await request.formData();
		const name = String(form.get('name') ?? '').trim();
		if (!name) return fail(400, { action: 'create' as const, error: 'List name is required.' });

		const res = await fetch('/api/reading-lists', {
			method: 'POST',
			headers: { 'content-type': 'application/json' },
			body: JSON.stringify({ name })
		});

		if (!res.ok) {
			return fail(res.status, {
				action: 'create' as const,
				error: await errorMessage(res, 'Failed to create reading list.')
			});
		}

		return { action: 'create' as const, success: true };
	},

	rename: async ({ request, fetch }) => {
		const form = await request.formData();
		const id = String(form.get('id') ?? '').trim();
		const name = String(form.get('name') ?? '').trim();
		if (!id) return fail(400, { action: 'rename' as const, error: 'Missing reading list.' });
		if (!name) return fail(400, { action: 'rename' as const, error: 'List name is required.' });

		const res = await fetch(`/api/reading-lists/${id}`, {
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

	delete: async ({ request, fetch }) => {
		const form = await request.formData();
		const id = String(form.get('id') ?? '').trim();
		if (!id) return fail(400, { action: 'delete' as const, error: 'Missing reading list.' });

		const res = await fetch(`/api/reading-lists/${id}`, { method: 'DELETE' });

		if (!res.ok) {
			return fail(res.status, {
				action: 'delete' as const,
				error: await errorMessage(res, 'Failed to delete reading list.')
			});
		}

		return { action: 'delete' as const, success: true };
	}
};
