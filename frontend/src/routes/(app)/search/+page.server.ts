import type { PageServerLoad } from './$types';
import { jsonOr } from '$lib/server/api';
import { parseLimitParam, parsePageParam, redirectToLastPage } from '$lib/server/pagination';
import type {
	Archive,
	ArchiveListResponse,
	AudioListItem,
	AudioListResponse,
	Imageset,
	ImagesetListResponse
} from '$lib/types';

const MIN_QUERY_LENGTH = 3;

export const load: PageServerLoad = async ({ fetch, url }) => {
	const q = (url.searchParams.get('q') ?? '').trim();
	const page = parsePageParam(url.searchParams.get('page'));
	const imagePage = parsePageParam(url.searchParams.get('image_page'));
	const audioPage = parsePageParam(url.searchParams.get('audio_page'));
	const limit = parseLimitParam(url.searchParams.get('limit'));
	// The backend's trigram filters count runes, so match that instead of
	// UTF-16 code units (a surrogate pair would otherwise pass but filter nothing).
	const canSearch = Array.from(q).length >= MIN_QUERY_LENGTH;

	let archives: Archive[] = [];
	let imagesets: Imageset[] = [];
	let audio: AudioListItem[] = [];
	let total = 0;
	let imageTotal = 0;
	let imageLimit = limit;
	let audioTotal = 0;
	let audioLimit = limit;

	if (canSearch) {
		const params = new URLSearchParams({ q, limit: String(limit) });
		const [archivesRes, imagesetsRes, audioRes] = await Promise.all([
			fetch(`/api/archives?${params}&page=${page}`),
			fetch(`/api/imagesets?${params}&page=${imagePage}`),
			fetch(`/api/audio?${params}&page=${audioPage}`)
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
			page: imagePage,
			limit
		});
		const audioData = await jsonOr<AudioListResponse>(audioRes, {
			items: [],
			total: 0,
			page: audioPage,
			limit
		});

		archives = archivesData.items ?? [];
		total = Number(archivesData.total);
		imagesets = imagesetsData.items ?? [];
		imageTotal = Number(imagesetsData.total);
		imageLimit = Number(imagesetsData.limit) || limit;
		audio = audioData.items ?? [];
		audioTotal = Number(audioData.total);
		audioLimit = Number(audioData.limit) || limit;

		redirectToLastPage(url, 'page', page, total, limit);
		redirectToLastPage(url, 'image_page', imagePage, imageTotal, imageLimit);
		redirectToLastPage(url, 'audio_page', audioPage, audioTotal, audioLimit);
	}

	return {
		q,
		canSearch,
		archives,
		total,
		page,
		limit,
		imagesets,
		imageTotal,
		imagePage,
		imageLimit,
		audio,
		audioTotal,
		audioPage,
		audioLimit
	};
};
