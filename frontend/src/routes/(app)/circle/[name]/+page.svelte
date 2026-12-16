<script lang="ts">
	import { resolve } from '$app/paths';
	import { page } from '$app/state';
	import { goto, replaceState, afterNavigate } from '$app/navigation';
	import * as Pagination from '$lib/components/ui/pagination';
	import * as Tabs from '$lib/components/ui/tabs/index.js';
	import { Badge } from '$lib/components/ui/badge';
	import { firstArchiveLibrary } from '$lib/types';
	import { ChevronLeft, UserGroup } from '@lucide/svelte';
	import ArchiveCard from '$lib/components/ArchiveCard.svelte';
	import AudioSection from '$lib/components/AudioSection.svelte';

	let { data } = $props();

	// The tag/character/parody/circle-by-name endpoints aren't library-scoped,
	// so there's no library context here; fall back to the first doujinshi
	// library rather than possibly an audio one.
	const archiveLibrary = $derived(firstArchiveLibrary(data.libraries));
	const archivesHref = $derived((archiveLibrary ? `/${archiveLibrary.id}` : '/') as `/${string}`);
	const hasArchives = $derived(data.total > 0);
	const hasAudio = $derived(data.audioSections.length > 0);

	type TabValue = 'archives' | 'audio';

	function tabFromUrl(): TabValue {
		return page.url.searchParams.get('tab') === 'audio' ? 'audio' : 'archives';
	}

	// replaceState updates page.state, not page.url, so a tab clicked in this
	// session must be read back from state - the URL still describes the
	// page that was rendered.
	function currentTab(): TabValue {
		const stored = page.state?.tab;

		return stored === 'audio' || stored === 'archives' ? stored : tabFromUrl();
	}

	// The tab lives in the URL so reloads, bookmarks, and returning from a
	// work keep the address bar naming what is visible.
	let tab = $state<TabValue>(currentTab());

	// afterNavigate fires for real navigations (including Back/Forward) but not
	// for the replaceState used by tab clicks.
	afterNavigate((nav) => {
		if (nav.type === 'goto') window.scrollTo({ top: 0, behavior: 'smooth' });
		tab = currentTab();
	});

	function setTab(next: string) {
		tab = next === 'audio' ? 'audio' : 'archives';

		const params = new URLSearchParams(page.url.searchParams);
		if (tab === 'archives') params.delete('tab');
		else params.set('tab', tab);

		const query = params.toString();
		replaceState(resolve(`/circle/${encodeURIComponent(data.name)}?${query}`), { tab });
	}
</script>

<svelte:head>
	<title>{data.name} | Shoka</title>
</svelte:head>

{#snippet archivesContent()}
	<div class="mb-4 flex items-center gap-2">
		<h2 class="text-lg font-semibold">Archives</h2>
		<span class="text-sm text-muted-foreground">({data.total})</span>
	</div>

	{#if data.archives.length === 0}
		<p class="text-muted-foreground">No archives found.</p>
	{:else}
		<div
			class="grid grid-cols-3 gap-2 sm:grid-cols-4 md:grid-cols-5 lg:grid-cols-6 xl:grid-cols-7 2xl:grid-cols-8"
		>
			{#each data.archives as archive (archive.id)}
				<ArchiveCard {archive} />
			{/each}
		</div>
	{/if}

	{#if data.total > data.limit}
		<div class="mt-8">
			<Pagination.Root
				count={data.total}
				perPage={data.limit}
				page={data.page}
				onPageChange={(p) =>
					goto(resolve(`/circle/${encodeURIComponent(data.name)}?page=${p}`), { noScroll: true })}
			>
				{#snippet children({ pages })}
					<Pagination.Content>
						<Pagination.Item>
							<Pagination.Previous />
						</Pagination.Item>
						{#each pages as p (p.key)}
							{#if p.type === 'ellipsis'}
								<Pagination.Item>
									<Pagination.Ellipsis />
								</Pagination.Item>
							{:else}
								<Pagination.Item>
									<Pagination.Link page={p} isActive={data.page === p.value} />
								</Pagination.Item>
							{/if}
						{/each}
						<Pagination.Item>
							<Pagination.Next />
						</Pagination.Item>
					</Pagination.Content>
				{/snippet}
			</Pagination.Root>
		</div>
	{/if}
{/snippet}

{#snippet audioContent()}
	<div class="space-y-8">
		{#each data.audioSections as section (section.library.id)}
			<AudioSection
				works={section.works}
				total={section.total}
				heading={section.library.name}
				href={`/${section.library.id}?circle=${encodeURIComponent(data.name)}`}
			/>
		{/each}
	</div>
{/snippet}

<div class="mx-auto max-w-screen-2xl px-4 py-8 sm:px-6">
	<a
		href={resolve(archivesHref)}
		class="mb-6 inline-flex items-center gap-1.5 text-sm text-muted-foreground transition-colors hover:text-foreground"
	>
		<ChevronLeft class="size-4" />
		Archives
	</a>

	<div class="mb-6 flex items-center gap-2">
		<UserGroup class="size-5 text-muted-foreground" />
		<h1 class="text-2xl font-bold">{data.name}</h1>
	</div>

	{#if data.artists.length > 0}
		<div class="mb-6 flex flex-wrap gap-1.5">
			{#each data.artists as artist (artist.id)}
				<Badge href={resolve(`/artist/${artist.id}`)} variant="secondary" class="text-sm">
					{artist.name}
				</Badge>
			{/each}
		</div>
	{/if}

	{#if hasArchives && hasAudio}
		<Tabs.Root bind:value={tab} onValueChange={setTab} class="gap-6">
			<Tabs.List class="self-center">
				<Tabs.Trigger value="archives">Archives</Tabs.Trigger>
				<Tabs.Trigger value="audio">Voice Works</Tabs.Trigger>
			</Tabs.List>

			<Tabs.Content value="archives">
				{@render archivesContent()}
			</Tabs.Content>

			<Tabs.Content value="audio">
				{@render audioContent()}
			</Tabs.Content>
		</Tabs.Root>
	{:else if hasArchives}
		{@render archivesContent()}
	{:else if hasAudio}
		{@render audioContent()}
	{:else}
		<p class="text-muted-foreground">No archives found.</p>
	{/if}
</div>
