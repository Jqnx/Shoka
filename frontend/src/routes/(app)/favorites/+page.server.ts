import type { PageServerLoad } from './$types';
import type { ArchiveListResponse, AudioListResponse, ImagesetListResponse } from '$lib/types';
import { jsonOr } from '$lib/server/api';
import { parseLimitParam, parsePageParam, redirectToLastPage } from '$lib/server/pagination';

export const load: PageServerLoad = async ({ fetch, url }) => {
	const page = parsePageParam(url.searchParams.get('page'));
	const imagesetPage = parsePageParam(url.searchParams.get('imageset_page'));
	const audioPage = parsePageParam(url.searchParams.get('audio_page'));
	const limit = parseLimitParam(url.searchParams.get('limit'));

	const [archivesRes, imagesetsRes, audioRes] = await Promise.all([
		fetch(`/api/archives/favorites?page=${page}&limit=${limit}`),
		fetch(`/api/imagesets?favorites=true&page=${imagesetPage}&limit=${limit}`),
		fetch(`/api/audio?favorites=true&page=${audioPage}&limit=${limit}`)
	]);

	const archivesData = await jsonOr<ArchiveListResponse>(archivesRes, {
		items: [],
		total: 0,
		page,
		limit
	});
	const imagesetsData = await jsonOr<ImagesetListResponse>(imagesetsRes, {
		items: [],
		total: 0,
		page: imagesetPage,
		limit
	});
	const audioData = await jsonOr<AudioListResponse>(audioRes, {
		items: [],
		total: 0,
		page: audioPage,
		limit
	});

	const total = Number(archivesData.total);
	const imagesetTotal = Number(imagesetsData.total);
	const imagesetLimit = Number(imagesetsData.limit) || limit;
	const audioTotal = Number(audioData.total);
	const audioLimit = Number(audioData.limit) || limit;

	redirectToLastPage(url, 'page', page, total, limit);
	redirectToLastPage(url, 'imageset_page', imagesetPage, imagesetTotal, imagesetLimit);
	redirectToLastPage(url, 'audio_page', audioPage, audioTotal, audioLimit);

	return {
		archives: archivesData.items ?? [],
		total,
		page,
		limit,
		imagesets: imagesetsData.items ?? [],
		imagesetTotal,
		imagesetPage,
		imagesetLimit,
		audio: audioData.items ?? [],
		audioTotal,
		audioPage,
		audioLimit
	};
};
