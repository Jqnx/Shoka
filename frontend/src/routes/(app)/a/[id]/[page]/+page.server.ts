import type { PageServerLoad } from './$types';
import type { Archive } from '$lib/types';
import { loadPageWorkReader } from '$lib/server/pageWorkReader';

// This route resets past the (app) layout (see +page@.svelte) for a
// chrome-free, full-bleed reader - which also means it skips that layout's
// own auth guard; loadPageWorkReader enforces it instead.
export const load: PageServerLoad = async (event) => {
	const result = await loadPageWorkReader<Archive>(event, {
		apiBase: '/api/archives',
		pageBase: '/a',
		kind: 'archive',
		notFoundMessage: 'Archive not found',
		noPagesMessage: 'Archive has no pages'
	});

	return {
		archive: result.work,
		settings: result.settings,
		favoritePages: result.favoritePages,
		initialPage: result.initialPage,
		canSetCover: result.canSetCover
	};
};
