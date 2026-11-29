import { redirect } from '@sveltejs/kit';
import type { PageServerLoad } from './$types';
import type { Archive, ArchiveListResponse, AudioListItem, AudioListResponse } from '$lib/types';

const DEFAULT_LIMIT = 40;
const MAX_LIMIT = 100;
const MIN_QUERY_LENGTH = 3;

function pageParam(raw: string | null): number {
	const parsed = parseInt(raw ?? '1', 10);

	return Number.isFinite(parsed) && parsed > 0 ? parsed : 1;
}

// A list can shrink between visits; send the request to the last real page
// instead of rendering a false empty state.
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

export const load: PageServerLoad = async ({ fetch, url }) => {
	const q = (url.searchParams.get('q') ?? '').trim();
	const page = pageParam(url.searchParams.get('page'));
	const audioPage = pageParam(url.searchParams.get('audio_page'));
	const limit = Math.min(
		MAX_LIMIT,
		Math.max(1, parseInt(url.searchParams.get('limit') ?? String(DEFAULT_LIMIT)) || DEFAULT_LIMIT)
	);
	// The backend's trigram filters count runes, so match that instead of
	// UTF-16 code units (a surrogate pair would otherwise pass but filter nothing).
	const canSearch = Array.from(q).length >= MIN_QUERY_LENGTH;

	let archives: Archive[] = [];
	let audio: AudioListItem[] = [];
	let total = 0;
	let audioTotal = 0;
	let audioLimit = limit;

	if (canSearch) {
		const params = new URLSearchParams({ q, limit: String(limit) });
		const [archivesRes, audioRes] = await Promise.all([
			fetch(`/api/archives?${params}&page=${page}`),
			fetch(`/api/audio?${params}&page=${audioPage}`)
		]);

		const archivesData: ArchiveListResponse = archivesRes.ok
			? await archivesRes.json()
			: { items: [], total: 0, page, limit };
		const audioData: AudioListResponse = audioRes.ok
			? await audioRes.json()
			: { items: [], total: 0, page: audioPage, limit };

		archives = archivesData.items ?? [];
		total = Number(archivesData.total);
		audio = audioData.items ?? [];
		audioTotal = Number(audioData.total);
		audioLimit = Number(audioData.limit) || limit;

		redirectToLastPage(url, 'page', page, total, limit);
		redirectToLastPage(url, 'audio_page', audioPage, audioTotal, audioLimit);
	}

	return { q, canSearch, archives, total, page, limit, audio, audioTotal, audioPage, audioLimit };
};
