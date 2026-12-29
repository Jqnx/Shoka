<script lang="ts">
	import * as Tabs from '$lib/components/ui/tabs/index.js';
	import ArchiveCard from '$lib/components/ArchiveCard.svelte';
	import ListPagination from '$lib/components/ListPagination.svelte';
	import AudioCard from '$lib/components/AudioCard.svelte';
	import { AudioLines, Images, Search } from '@lucide/svelte';
	import { createUrlTabs } from '$lib/urlTabs.svelte';

	let { data } = $props();

	const tabState = createUrlTabs({
		path: '/search',
		tabs: ['archives', 'imagesets', 'audio'] as const,
		defaultTab: 'archives',
		pageParams: { page: 'archives', image_page: 'imagesets', audio_page: 'audio' }
	});
</script>

<svelte:head>
	<title>Search | Shoka</title>
</svelte:head>

<div class="mx-auto max-w-screen-2xl px-4 py-8 sm:px-6">
	{#if !data.canSearch}
		<div class="flex flex-col items-center justify-center py-24 text-center">
			<Search class="mb-3 size-10 text-muted-foreground/40" />
			<p class="text-base font-medium text-foreground">
				Type at least 3 characters in the search bar.
			</p>
		</div>
	{:else}
		<h1 class="mb-6 text-xl font-semibold">Results for “{data.q}”</h1>

		<Tabs.Root value={tabState.tab} onValueChange={tabState.setTab} class="gap-6">
			<Tabs.List class="self-center">
				<Tabs.Trigger value="archives">Archives</Tabs.Trigger>
				<Tabs.Trigger value="imagesets">Image sets</Tabs.Trigger>
				<Tabs.Trigger value="audio">Voice Works</Tabs.Trigger>
			</Tabs.List>

			<Tabs.Content value="archives" class="text-sm">
				{#if data.total === 0}
					<div class="flex flex-col items-center justify-center py-24 text-center">
						<Search class="mb-3 size-10 text-muted-foreground/40" />
						<p class="text-base font-medium text-foreground">No matching archives</p>
					</div>
				{:else}
					<div
						class="grid grid-cols-3 gap-2 sm:grid-cols-4 md:grid-cols-5 lg:grid-cols-6 xl:grid-cols-7 2xl:grid-cols-8"
					>
						{#each data.archives as archive (archive.id)}
							<ArchiveCard {archive} />
						{/each}
					</div>
				{/if}

				<ListPagination
					count={data.total}
					perPage={data.limit}
					page={data.page}
					onPageChange={(p) => tabState.goToPage('page', p)}
				/>
			</Tabs.Content>

			<Tabs.Content value="imagesets" class="text-sm">
				{#if data.imageTotal === 0}
					<div class="flex flex-col items-center justify-center py-24 text-center">
						<Images class="mb-3 size-10 text-muted-foreground/40" />
						<p class="text-base font-medium text-foreground">No matching image sets</p>
					</div>
				{:else}
					<div
						class="grid grid-cols-3 gap-2 sm:grid-cols-4 md:grid-cols-5 lg:grid-cols-6 xl:grid-cols-7 2xl:grid-cols-8"
					>
						{#each data.imagesets as imageset (imageset.id)}
							<ArchiveCard archive={imageset} kind="imageset" />
						{/each}
					</div>
				{/if}

				<ListPagination
					count={data.imageTotal}
					perPage={data.imageLimit}
					page={data.imagePage}
					onPageChange={(p) => tabState.goToPage('image_page', p)}
				/>
			</Tabs.Content>

			<Tabs.Content value="audio" class="text-sm">
				{#if data.audioTotal === 0}
					<div class="flex flex-col items-center justify-center py-24 text-center">
						<AudioLines class="mb-3 size-10 text-muted-foreground/40" />
						<p class="text-base font-medium text-foreground">No matching voice works</p>
					</div>
				{:else}
					<div
						class="grid grid-cols-2 gap-3 sm:grid-cols-3 md:grid-cols-4 lg:grid-cols-5 xl:grid-cols-6 2xl:grid-cols-7"
					>
						{#each data.audio as work (work.id)}
							<AudioCard audio={work} />
						{/each}
					</div>
				{/if}

				<ListPagination
					count={data.audioTotal}
					perPage={data.audioLimit}
					page={data.audioPage}
					onPageChange={(p) => tabState.goToPage('audio_page', p)}
				/>
			</Tabs.Content>
		</Tabs.Root>
	{/if}
</div>
