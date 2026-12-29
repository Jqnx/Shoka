import { error, fail, redirect } from '@sveltejs/kit';
import type { Actions, PageServerLoad } from './$types';
import { errorMessage, jsonOr } from '$lib/server/api';
import { guard } from '$lib/server/guard';
import type {
	Artist,
	ArchiveLanguage,
	ArchiveListResponse,
	AudioListResponse,
	ImagesetFacetsResponse,
	ImagesetListResponse,
	Character,
	Circle,
	MetadataSourceInfo,
	Parody,
	SortOptionResponse,
	Tag,
	VoiceActor
} from '$lib/types';

import { parseLimitParam, parsePageParam } from '$lib/server/pagination';

function buildLibraryQueryParams(
	libraryId: string,
	page: number,
	limit: number,
	filters: Record<string, string | string[]>
): URLSearchParams {
	const params = new URLSearchParams({
		library_id: libraryId,
		page: String(page),
		limit: String(limit)
	});

	for (const [key, value] of Object.entries(filters)) {
		if (Array.isArray(value)) {
			for (const entry of value) params.append(key, entry);
		} else if (value) {
			params.set(key, value);
		}
	}

	return params;
}

async function redirectToRandomWork(
	fetchFn: typeof globalThis.fetch,
	url: URL,
	params: URLSearchParams,
	options: {
		endpoint: string;
		detailPath: string;
		notFoundMessage: string;
		failureMessage: string;
		includeFrom: boolean;
	}
): Promise<never> {
	const randomParams = new URLSearchParams(params);
	randomParams.delete('page');
	randomParams.delete('limit');

	const res = await fetchFn(`${options.endpoint}?${randomParams}`);
	if (res.status === 404) error(404, options.notFoundMessage);
	if (!res.ok) error(500, options.failureMessage);

	const { id }: { id: string } = await res.json();
	if (!options.includeFrom) redirect(303, `${options.detailPath}/${id}`);

	const fromParams = new URLSearchParams(url.searchParams);
	fromParams.delete('shuffle');
	const fromQuery = fromParams.toString();
	const from = fromQuery ? `${url.pathname}?${fromQuery}` : url.pathname;
	redirect(303, `${options.detailPath}/${id}?from=${encodeURIComponent(from)}`);
}

export const load: PageServerLoad = async ({ fetch, url, params, parent }) => {
	const { libraries } = await parent();
	const library = libraries.find((l) => l.id === params.libraryId);
	if (!library) error(404, 'Library not found');

	const page = parsePageParam(url.searchParams.get('page'));
	const limit = parseLimitParam(url.searchParams.get('limit'));

	if (library.type === 'imageset') {
		const rawRating = url.searchParams.get('rating') ?? '';
		const rawReadStatus = url.searchParams.get('read_status') ?? '';
		const readStatus = ['unread', 'in_progress', 'completed'].includes(rawReadStatus)
			? rawReadStatus
			: '';
		const filters = {
			q: url.searchParams.get('q') ?? '',
			rating: /^[1-5]$/.test(rawRating) ? rawRating : '',
			read_status: readStatus,
			sort: url.searchParams.get('sort') ?? '',
			tag: url.searchParams.getAll('tag'),
			artist: url.searchParams.getAll('artist')
		};

		const imagesetParams = buildLibraryQueryParams(library.id, page, limit, filters);

		if (url.searchParams.has('shuffle')) {
			await redirectToRandomWork(fetch, url, imagesetParams, {
				endpoint: '/api/imagesets/random',
				detailPath: '/imageset',
				notFoundMessage: 'No image sets match the current filters',
				failureMessage: 'Failed to pick a random image set',
				includeFrom: true
			});
		}

		const facetsParams = new URLSearchParams({ library_id: library.id });
		const [res, facetsRes, sortOptionsRes] = await Promise.all([
			fetch(`/api/imagesets?${imagesetParams}`),
			fetch(`/api/imagesets/facets?${facetsParams}`),
			fetch('/api/imagesets/sort-options')
		]);

		const imagesetsData = await jsonOr<ImagesetListResponse>(res, {
			items: [],
			total: 0,
			page,
			limit
		});
		const facets = await jsonOr<ImagesetFacetsResponse>(facetsRes, { artists: [], tags: [] });
		const artists = facets.artists ?? [];
		const tags = facets.tags ?? [];
		const sortOptions = await jsonOr<SortOptionResponse[]>(sortOptionsRes, []);

		return {
			kind: 'imageset' as const,
			library,
			imagesets: imagesetsData.items ?? [],
			total: Number(imagesetsData.total),
			page,
			limit,
			filters,
			artists,
			tags,
			sortOptions
		};
	}

	// An audio library is browsed exactly like a doujinshi one, at its own
	// library URL; only the data and the rendered view differ.
	if (library.type === 'audio') {
		const rawRating = url.searchParams.get('rating') ?? '';
		const rawPlayStatus = url.searchParams.get('play_status') ?? '';
		const playStatus = ['unplayed', 'in_progress', 'finished'].includes(rawPlayStatus)
			? rawPlayStatus
			: '';
		const filters = {
			q: url.searchParams.get('q') ?? '',
			favorites: url.searchParams.get('favorites') === 'true' ? 'true' : '',
			rating: /^[1-5]$/.test(rawRating) ? rawRating : '',
			play_status: playStatus,
			sort: url.searchParams.get('sort') ?? '',
			tag: url.searchParams.getAll('tag'),
			artist: url.searchParams.getAll('artist'),
			circle: url.searchParams.getAll('circle'),
			voice_actor: url.searchParams.getAll('voice_actor')
		};

		const audioParams = buildLibraryQueryParams(library.id, page, limit, filters);

		if (url.searchParams.has('shuffle')) {
			await redirectToRandomWork(fetch, url, audioParams, {
				endpoint: '/api/audio/random',
				detailPath: '/audio',
				notFoundMessage: 'No works match the current filters',
				failureMessage: 'Failed to pick a random work',
				includeFrom: false
			});
		}

		const [res, artistsRes, tagsRes, circlesRes, voiceActorsRes, languagesRes, sortOptionsRes] =
			await Promise.all([
				fetch(`/api/audio?${audioParams}`),
				fetch('/api/artists/all'),
				fetch('/api/tags/all'),
				fetch('/api/circles/all'),
				fetch('/api/voice-actors/all'),
				fetch('/api/archives/languages'),
				fetch('/api/audio/sort-options')
			]);

		const audio = await jsonOr<AudioListResponse>(res, {
			items: [],
			total: 0,
			page,
			limit
		});
		const artists = await jsonOr<Artist[]>(artistsRes, []);
		const tags = await jsonOr<Tag[]>(tagsRes, []);
		const allCircles = await jsonOr<Circle[]>(circlesRes, []);
		const voiceActors = await jsonOr<VoiceActor[]>(voiceActorsRes, []);
		const languages = await jsonOr<ArchiveLanguage[]>(languagesRes, []);
		const sortOptions = await jsonOr<SortOptionResponse[]>(sortOptionsRes, []);

		return {
			kind: 'audio' as const,
			library,
			audio: audio.items ?? [],
			total: Number(audio.total),
			page,
			limit,
			filters,
			artists,
			tags,
			allCircles,
			voiceActors,
			languages,
			sortOptions
		};
	}

	// Only 'true'/'false' are meaningful here - the backend ignores anything
	// else and filters on neither, so normalising junk to '' keeps the UI's
	// displayed selection honest about what was actually applied.
	const rawHasPHash = url.searchParams.get('has_phash');
	const hasPHash = rawHasPHash === 'true' || rawHasPHash === 'false' ? rawHasPHash : '';

	// Only a single digit 1-5 filters; anything else (3.5, 4abc, 99) is
	// treated as unset so the UI's highlighted star matches what the
	// backend actually applied.
	const rawRating = url.searchParams.get('rating') ?? '';
	const rating = /^[1-5]$/.test(rawRating) ? rawRating : '';

	const rawReadStatus = url.searchParams.get('read_status') ?? '';
	const readStatus = ['unread', 'in_progress', 'completed'].includes(rawReadStatus)
		? rawReadStatus
		: '';

	const filters = {
		q: url.searchParams.get('q') ?? '',
		has_phash: hasPHash,
		rating,
		read_status: readStatus,
		sort: url.searchParams.get('sort') ?? '',
		category: url.searchParams.get('category') ?? '',
		language: url.searchParams.get('language') ?? '',
		tag: url.searchParams.getAll('tag'),
		character: url.searchParams.getAll('character'),
		parody: url.searchParams.getAll('parody'),
		circle: url.searchParams.getAll('circle'),
		artist: url.searchParams.getAll('artist')
	};

	const archiveParams = buildLibraryQueryParams(library.id, page, limit, filters);

	if (url.searchParams.has('shuffle')) {
		await redirectToRandomWork(fetch, url, archiveParams, {
			endpoint: '/api/archives/random',
			detailPath: '/a',
			notFoundMessage: 'No archives match the current filters',
			failureMessage: 'Failed to pick a random archive',
			includeFrom: true
		});
	}

	const [
		archivesRes,
		artistsRes,
		tagsRes,
		charactersRes,
		parodiesRes,
		circlesRes,
		sortOptionsRes,
		categoriesRes,
		languagesRes,
		sourcesRes
	] = await Promise.all([
		fetch(`/api/archives?${archiveParams}`),
		fetch('/api/artists/all'),
		fetch('/api/tags/all'),
		fetch('/api/characters/all'),
		fetch('/api/parodies/all'),
		fetch('/api/circles/all'),
		fetch('/api/archives/sort-options'),
		fetch('/api/archives/categories'),
		fetch('/api/archives/languages'),
		// Which sources the bulk-identify picker may offer. Enablement is
		// per-library, and the backend silently skips a source that's disabled
		// for the archive's library, so the picker needs this to avoid
		// offering a no-op.
		fetch(`/api/metadata/sources?library_id=${library.id}`)
	]);

	const archivesData = await jsonOr<ArchiveListResponse>(archivesRes, {
		items: [],
		total: 0,
		page,
		limit
	});
	const artists = await jsonOr<Artist[]>(artistsRes, []);
	const tags = await jsonOr<Tag[]>(tagsRes, []);
	const characters = await jsonOr<Character[]>(charactersRes, []);
	const parodies = await jsonOr<Parody[]>(parodiesRes, []);
	const allCircles = await jsonOr<Circle[]>(circlesRes, []);
	const sortOptions = await jsonOr<SortOptionResponse[]>(sortOptionsRes, []);
	const categories = await jsonOr<string[]>(categoriesRes, []);
	const languages = await jsonOr<ArchiveLanguage[]>(languagesRes, []);
	const metadataSources = await jsonOr<MetadataSourceInfo[]>(sourcesRes, []);

	return {
		kind: 'archive' as const,
		library,
		archives: archivesData.items ?? [],
		total: Number(archivesData.total),
		page,
		limit,
		filters,
		artists,
		tags,
		characters,
		parodies,
		allCircles,
		sortOptions,
		categories,
		languages,
		metadataSources
	};
};

// Every bulk endpoint answers with this shape and is deliberately
// partial-success: a single bad archive lands in `failed` instead of
// rolling back the ones that worked.
type BulkResult = {
	requested: number;
	succeeded: number;
	failed: { id: string; error: string }[];
};

function summarize(action: string, result: BulkResult) {
	return {
		action,
		success: true as const,
		requested: result.requested,
		succeeded: result.succeeded,
		failed: result.failed?.length ?? 0
	};
}

export const actions: Actions = {
	bulkProgress: async ({ request, fetch }) => {
		const form = await request.formData();
		const ids = form.getAll('ids').map(String);
		const read = form.get('read') === 'true';
		if (ids.length === 0) {
			return fail(400, { action: 'bulkProgress' as const, error: 'No archives selected.' });
		}

		const res = await fetch('/api/archives/bulk/progress', {
			method: 'PUT',
			headers: { 'content-type': 'application/json' },
			body: JSON.stringify({ ids, read })
		});
		if (!res.ok) {
			return fail(res.status, {
				action: 'bulkProgress' as const,
				error: await errorMessage(res, 'Failed to update archives.')
			});
		}
		return summarize(read ? 'markRead' : 'markUnread', await res.json());
	},

	bulkIdentify: async ({ request, fetch, locals }) => {
		const denied = guard(
			locals.user,
			{ metadata: ['fetch'] },
			'bulkIdentify',
			'You cannot fetch metadata.'
		);
		if (denied) return denied;

		const form = await request.formData();
		const ids = form.getAll('ids').map(String);
		if (ids.length === 0) {
			return fail(400, { action: 'bulkIdentify' as const, error: 'No archives selected.' });
		}

		// Omitted means "run the normal priority-ordered pipeline"; the backend
		// rejects an unknown name outright, so only send a non-empty one.
		const source = String(form.get('source') ?? '').trim();

		const res = await fetch('/api/archives/bulk/metadata', {
			method: 'POST',
			headers: { 'content-type': 'application/json' },
			body: JSON.stringify(source ? { ids, source } : { ids })
		});
		if (!res.ok) {
			return fail(res.status, {
				action: 'bulkIdentify' as const,
				error: await errorMessage(res, 'Failed to queue identification.')
			});
		}
		return summarize('identify', await res.json());
	},

	bulkEdit: async ({ request, fetch, locals }) => {
		const denied = guard(
			locals.user,
			{ archive: ['update'] },
			'bulkEdit',
			'You cannot edit archives.'
		);
		if (denied) return denied;

		const form = await request.formData();
		const ids = form.getAll('ids').map(String);
		if (ids.length === 0) {
			return fail(400, { action: 'bulkEdit' as const, error: 'No archives selected.' });
		}

		// Relations are additive on the backend (existing values are kept and
		// unioned with these), and an omitted key means "leave alone" - so
		// empty lists are dropped rather than sent, which would be a no-op
		// anyway. Scalars overwrite, and '' is how you deliberately blank one,
		// hence the explicit "was it submitted at all" check.
		const body: Record<string, unknown> = { ids };
		for (const field of ['artists', 'tags', 'parodies', 'circles', 'characters']) {
			const values = form.getAll(field).map(String).filter(Boolean);
			if (values.length > 0) body[field] = values;
		}
		for (const field of ['language', 'category']) {
			if (form.has(field)) body[field] = String(form.get(field) ?? '');
		}

		const res = await fetch('/api/archives/bulk', {
			method: 'PATCH',
			headers: { 'content-type': 'application/json' },
			body: JSON.stringify(body)
		});
		if (!res.ok) {
			return fail(res.status, {
				action: 'bulkEdit' as const,
				error: await errorMessage(res, 'Failed to update archives.')
			});
		}
		return summarize('edit', await res.json());
	},

	bulkAudioPlayed: async ({ request, fetch }) => {
		const form = await request.formData();
		const ids = form.getAll('ids').map(String);
		const played = form.get('played') === 'true';
		if (ids.length === 0) {
			return fail(400, { action: 'bulkAudioPlayed' as const, error: 'No works selected.' });
		}

		const res = await fetch('/api/audio/bulk/played', {
			method: 'PUT',
			headers: { 'content-type': 'application/json' },
			body: JSON.stringify({ ids, played })
		});
		if (!res.ok) {
			return fail(res.status, {
				action: 'bulkAudioPlayed' as const,
				error: await errorMessage(res, 'Failed to update audio works.')
			});
		}
		return summarize(played ? 'markPlayed' : 'markUnplayed', await res.json());
	},

	bulkAudioEdit: async ({ request, fetch, locals }) => {
		const denied = guard(
			locals.user,
			{ audio: ['update'] },
			'bulkAudioEdit',
			'You cannot edit audio works.'
		);
		if (denied) return denied;

		const form = await request.formData();
		const ids = form.getAll('ids').map(String);
		if (ids.length === 0) {
			return fail(400, { action: 'bulkAudioEdit' as const, error: 'No works selected.' });
		}

		// Relations merge on the backend and an omitted key means "leave alone",
		// so empty lists are dropped. Scalars overwrite, and '' is how you
		// deliberately blank one, hence the explicit "was it submitted" check.
		const body: Record<string, unknown> = { ids };
		for (const field of ['artists', 'tags', 'voice_actors']) {
			const values = form.getAll(field).map(String).filter(Boolean);
			if (values.length > 0) body[field] = values;
		}
		for (const field of ['language', 'circle']) {
			if (form.has(field)) body[field] = String(form.get(field) ?? '');
		}

		const res = await fetch('/api/audio/bulk', {
			method: 'PATCH',
			headers: { 'content-type': 'application/json' },
			body: JSON.stringify(body)
		});
		if (!res.ok) {
			return fail(res.status, {
				action: 'bulkAudioEdit' as const,
				error: await errorMessage(res, 'Failed to update audio works.')
			});
		}
		return summarize('audioEdit', await res.json());
	}
};
