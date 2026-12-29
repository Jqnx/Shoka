import type { PageServerLoad } from './$types';
import type { Imageset } from '$lib/types';
import { loadPageWorkReader } from '$lib/server/pageWorkReader';

export const load: PageServerLoad = async (event) => {
	const result = await loadPageWorkReader<Imageset>(event, {
		apiBase: '/api/imagesets',
		pageBase: '/imageset',
		kind: 'imageset',
		notFoundMessage: 'Image set not found',
		noPagesMessage: 'Image set has no pages'
	});

	return {
		imageset: result.work,
		settings: result.settings,
		favoritePages: result.favoritePages,
		initialPage: result.initialPage,
		canSetCover: result.canSetCover
	};
};
