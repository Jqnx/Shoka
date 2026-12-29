import { error } from '@sveltejs/kit';
import type { Actions, PageServerLoad } from './$types';
import type { Imageset } from '$lib/types';
import {
	createPageWorkActions,
	deleteWorkAction,
	refreshMetadataAction
} from '$lib/server/pageWorkActions';

export const load: PageServerLoad = async ({ fetch, params }) => {
	const res = await fetch(`/api/imagesets/${params.id}`);
	if (res.status === 404) error(404, 'Image set not found');
	if (!res.ok) error(500, 'Failed to load image set');

	const imageset: Imageset = await res.json();

	return { imageset };
};

export const actions: Actions = {
	...createPageWorkActions('/api/imagesets', 'imageset'),

	refreshMetadata: refreshMetadataAction('/api/imagesets'),

	deleteImageset: (event) =>
		deleteWorkAction(event, {
			apiBase: '/api/imagesets',
			kind: 'imageset',
			action: 'deleteImageset',
			guardMessage: 'You cannot delete image sets.',
			failureMessage: 'Failed to delete image set.',
			useLibraryFallback: true
		})
};
