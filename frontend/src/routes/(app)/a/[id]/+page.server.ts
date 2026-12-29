import { error, fail } from '@sveltejs/kit';
import type { Actions, PageServerLoad } from './$types';
import type { Archive, ArchiveLanguage, Artist, Character, Circle, Parody, Tag } from '$lib/types';
import { errorMessage, jsonOr } from '$lib/server/api';
import { guard } from '$lib/server/guard';
import { createPageWorkActions, deleteWorkAction } from '$lib/server/pageWorkActions';

export const load: PageServerLoad = async ({ fetch, params }) => {
	const [
		archiveRes,
		categoriesRes,
		languagesRes,
		artistsRes,
		tagsRes,
		charactersRes,
		parodiesRes,
		circlesRes
	] = await Promise.all([
		fetch(`/api/archives/${params.id}`),
		fetch('/api/archives/categories'),
		fetch('/api/archives/languages'),
		fetch('/api/artists/all'),
		fetch('/api/tags/all'),
		fetch('/api/characters/all'),
		fetch('/api/parodies/all'),
		fetch('/api/circles/all')
	]);
	if (archiveRes.status === 404) error(404, 'Archive not found');
	if (!archiveRes.ok) error(500, 'Failed to load archive');
	const archive: Archive = await archiveRes.json();
	const categories = await jsonOr<string[]>(categoriesRes, []);
	const languages = await jsonOr<ArchiveLanguage[]>(languagesRes, []);
	const allArtists = await jsonOr<Artist[]>(artistsRes, []);
	const allTags = await jsonOr<Tag[]>(tagsRes, []);
	const allCharacters = await jsonOr<Character[]>(charactersRes, []);
	const allParodies = await jsonOr<Parody[]>(parodiesRes, []);
	const allCircles = await jsonOr<Circle[]>(circlesRes, []);
	return {
		archive,
		categories,
		languages,
		allArtists,
		allTags,
		allCharacters,
		allParodies,
		allCircles
	};
};

const workActions = createPageWorkActions('/api/archives', 'archive');

export const actions: Actions = {
	update: async ({ request, fetch, params, locals }) => {
		const denied = guard(
			locals.user,
			{ archive: ['update'] },
			'update',
			'You cannot edit archives.'
		);
		if (denied) return denied;

		const form = await request.formData();

		const title = String(form.get('title') ?? '').trim();
		if (!title) {
			return fail(400, { error: 'Title cannot be empty.' });
		}

		const body: Record<string, unknown> = {
			title,
			summary: String(form.get('summary') ?? ''),
			category: String(form.get('category') ?? ''),
			// The archive GET response only ever exposes language as a converted
			// display name ("English"), while the backend stores (and this PATCH
			// endpoint writes back) a raw ISO 639-1 code with no name->code
			// conversion of its own. EditArchiveSheet resolves the archive's
			// display name to its code via /api/archives/languages before
			// prefilling the field, so what's submitted here is already the
			// correct code (or '' to clear it) - safe to always send.
			language: String(form.get('language') ?? ''),
			artists: form.getAll('artists').map(String),
			tags: form.getAll('tags').map(String),
			parodies: form.getAll('parodies').map(String),
			circles: form.getAll('circles').map(String),
			characters: form.getAll('characters').map(String),
			// The edit sheet always round-trips the current list, so an
			// untouched save is a no-op and an emptied list genuinely clears.
			urls: form.getAll('urls').map(String)
		};

		// release_date can't be explicitly cleared via this endpoint (a nil
		// value there means "leave unchanged", same as an omitted key), so
		// only send it when the user actually set a date.
		const releaseDate = String(form.get('release_date') ?? '').trim();
		if (releaseDate) {
			body.release_date = `${releaseDate}T00:00:00Z`;
		}

		const res = await fetch(`/api/archives/${params.id}`, {
			method: 'PATCH',
			headers: { 'content-type': 'application/json' },
			body: JSON.stringify(body)
		});

		if (!res.ok) {
			return fail(res.status, { error: await errorMessage(res, 'Failed to update archive.') });
		}

		return { success: true };
	},

	...workActions,

	saveMetadata: async ({ fetch, params, locals }) => {
		const denied = guard(
			locals.user,
			{ metadata: ['write'] },
			'saveMetadata',
			'You cannot write metadata.'
		);
		if (denied) return denied;

		const res = await fetch(`/api/archives/${params.id}/metadata/save`, { method: 'POST' });

		if (!res.ok) {
			return fail(res.status, {
				action: 'saveMetadata' as const,
				error: await errorMessage(res, 'Failed to save metadata to file.')
			});
		}

		return { action: 'saveMetadata' as const, success: true };
	},

	deleteArchive: (event) =>
		deleteWorkAction(event, {
			apiBase: '/api/archives',
			kind: 'archive',
			action: 'deleteArchive',
			guardMessage: 'You cannot delete archives.',
			failureMessage: 'Failed to delete archive.',
			useLibraryFallback: false
		})
};
