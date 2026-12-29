import { error, redirect } from '@sveltejs/kit';
import type { ReaderSettings } from '$lib/types';
import { can, type Permissions } from '$lib/auth/permissions';
import type { PageWorkKind } from '$lib/workKind';
import { jsonOr } from '$lib/server/api';

const DEFAULT_READER_SETTINGS: ReaderSettings = {
	view_mode: 'paged',
	reading_direction: 'rtl',
	page_layout: 'single',
	fit_mode: 'height',
	background: 'black',
	slideshow_interval_seconds: 5,
	slideshow_loop: true
};

type ReaderWork = {
	id: string;
	title: string;
	page_count: number;
	cover_page: number;
};

type ReaderLoadEvent = {
	locals: App.Locals;
	fetch: typeof fetch;
	params: { id: string; page: string };
};

type ReaderLoadConfig = {
	apiBase: string;
	pageBase: string;
	kind: PageWorkKind;
	notFoundMessage: string;
	noPagesMessage: string;
};

export async function loadPageWorkReader<W extends ReaderWork>(
	event: ReaderLoadEvent,
	config: ReaderLoadConfig
): Promise<{
	work: W;
	settings: ReaderSettings;
	favoritePages: number[];
	initialPage: number;
	canSetCover: boolean;
}> {
	if (!event.locals.user) redirect(302, '/login');

	const [workRes, settingsRes, favoritePagesRes] = await Promise.all([
		event.fetch(`${config.apiBase}/${event.params.id}`),
		event.fetch('/api/reader-settings'),
		event.fetch(`${config.apiBase}/${event.params.id}/favorite-pages`)
	]);

	if (workRes.status === 404) error(404, config.notFoundMessage);
	if (!workRes.ok)
		error(500, `Failed to load ${config.kind === 'archive' ? 'archive' : 'image set'}`);
	const work: W = await workRes.json();

	if (work.page_count < 1) error(404, config.noPagesMessage);

	const rawPage = Number(event.params.page);
	if (!Number.isInteger(rawPage) || rawPage < 1) {
		redirect(302, `${config.pageBase}/${event.params.id}/1`);
	}
	if (rawPage > work.page_count) {
		redirect(302, `${config.pageBase}/${event.params.id}/${work.page_count}`);
	}

	const settings = await jsonOr<ReaderSettings>(settingsRes, DEFAULT_READER_SETTINGS);
	const favoritePages = (await jsonOr<{ indices?: number[] }>(favoritePagesRes, {})).indices ?? [];

	const coverPermission: Permissions =
		config.kind === 'archive' ? { archive: ['cover'] } : { imageset: ['cover'] };

	return {
		work,
		settings,
		favoritePages,
		initialPage: rawPage - 1,
		canSetCover: can(event.locals.user, coverPermission)
	};
}
