<script lang="ts">
	import Reader from '$lib/components/reader/Reader.svelte';
	import type { ReaderSettings } from '$lib/types';
	import { workKinds, type PageWorkKind } from '$lib/workKind';

	type ReaderWork = {
		id: string;
		title: string;
		page_count: number;
		cover_page: number;
	};

	let {
		kind,
		work,
		settings,
		favoritePages,
		initialPage,
		canSetCover
	}: {
		kind: PageWorkKind;
		work: ReaderWork;
		settings: ReaderSettings;
		favoritePages: number[];
		initialPage: number;
		canSetCover: boolean;
	} = $props();

	const workKind = $derived(workKinds[kind]);
</script>

<Reader
	archiveId={work.id}
	apiBase={`${workKind.apiBase}/${work.id}`}
	pageHrefPrefix={workKind.detailPath}
	title={work.title}
	pageCount={work.page_count}
	backHref={`${workKind.detailPath}/${work.id}`}
	initialSettings={settings}
	{favoritePages}
	{initialPage}
	initialCoverPage={work.cover_page}
	{canSetCover}
/>
