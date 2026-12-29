<script lang="ts">
	import * as Sidebar from '$lib/components/ui/sidebar';
	import * as Tabs from '$lib/components/ui/tabs/index.js';
	import ArchiveCard from '$lib/components/ArchiveCard.svelte';
	import AudioCard from '$lib/components/AudioCard.svelte';
	import ListPagination from '$lib/components/ListPagination.svelte';
	import FavoritePagesGrid from '$lib/components/favorites/FavoritePagesGrid.svelte';
	import { AudioLines, Images, Search } from '@lucide/svelte';
	import { createUrlTabs } from '$lib/urlTabs.svelte';

	let { data } = $props();

	const tabState = createUrlTabs({
		path: '/favorites',
		tabs: ['archives', 'imagesets', 'audio', 'pages'] as const,
		defaultTab: 'archives',
		pageParams: { page: 'archives', imageset_page: 'imagesets', audio_page: 'audio' }
	});
</script>

<svelte:head>
	<title>Favorites | Shoka</title>
</svelte:head>

<Sidebar.Provider open={false}>
	<Sidebar.Inset class="bg-transparent">
		<div class="flex flex-wrap items-center justify-between gap-2 px-4 py-3 sm:px-6">
			<h1 class="text-base font-semibold">Favorites</h1>
		</div>

		<div class="px-4 py-4 sm:px-6">
			<Tabs.Root value={tabState.tab} onValueChange={tabState.setTab} class="gap-6">
				<Tabs.List class="self-center">
					<Tabs.Trigger value="archives">Archives</Tabs.Trigger>
					<Tabs.Trigger value="imagesets">Image sets</Tabs.Trigger>
					<Tabs.Trigger value="audio">Audio</Tabs.Trigger>
					<Tabs.Trigger value="pages">Pages</Tabs.Trigger>
				</Tabs.List>

				<Tabs.Content value="archives" class="text-sm">
					{#if data.archives.length === 0}
						<div class="flex flex-col items-center justify-center py-24 text-center">
							<Search class="mb-3 size-10 text-muted-foreground/40" />
							<p class="text-base font-medium text-foreground">No favorites yet</p>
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
					{#if data.imagesets.length === 0}
						<div class="flex flex-col items-center justify-center py-24 text-center">
							<Images class="mb-3 size-10 text-muted-foreground/40" />
							<p class="text-base font-medium text-foreground">No favorite image sets yet</p>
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
						count={data.imagesetTotal}
						perPage={data.imagesetLimit}
						page={data.imagesetPage}
						onPageChange={(p) => tabState.goToPage('imageset_page', p)}
					/>
				</Tabs.Content>

				<Tabs.Content value="audio" class="text-sm">
					{#if data.audioTotal === 0}
						<div class="flex flex-col items-center justify-center py-24 text-center">
							<AudioLines class="mb-3 size-10 text-muted-foreground/40" />
							<p class="text-base font-medium text-foreground">No favorite audio yet</p>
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

				<Tabs.Content value="pages" class="text-sm">
					<!-- bits-ui keeps every tab panel mounted and only hides the
					     inactive ones, so the grid is gated explicitly to stay
					     lazy: no fetch on page load, a fresh one per activation. -->
					{#if tabState.tab === 'pages'}
						<FavoritePagesGrid />
					{/if}
				</Tabs.Content>
			</Tabs.Root>
		</div>
	</Sidebar.Inset>
</Sidebar.Provider>
