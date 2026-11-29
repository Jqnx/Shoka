<script lang="ts">
	import * as Pagination from '$lib/components/ui/pagination';
	import * as Tabs from '$lib/components/ui/tabs/index.js';
	import ArchiveCard from '$lib/components/ArchiveCard.svelte';
	import AudioCard from '$lib/components/AudioCard.svelte';
	import { AudioLines, Search } from '@lucide/svelte';
	import { goto, replaceState, afterNavigate } from '$app/navigation';
	import { resolve } from '$app/paths';
	import { page } from '$app/state';

	let { data } = $props();

	type TabValue = 'archives' | 'audio';

	function tabFromUrl(): TabValue {
		return page.url.searchParams.get('tab') === 'audio' ? 'audio' : 'archives';
	}

	// replaceState updates page.state, not page.url, so a tab clicked in this
	// session must be read back from state - the URL still describes the page
	// that was rendered.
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
		replaceState(resolve(`/search?${query}`), { tab });
	}

	// Archives and voice works paginate independently: they share the page
	// URL, so each tab carries its own page parameter and remembers itself.
	function goToPage(param: 'page' | 'audio_page', value: number) {
		const params = new URLSearchParams(page.url.searchParams);
		params.set(param, String(value));
		params.set('tab', param === 'audio_page' ? 'audio' : 'archives');
		goto(resolve(`${page.url.pathname}?${params}`), { noScroll: true });
	}
</script>

<svelte:head>
	<title>Search | Shoka</title>
</svelte:head>

{#snippet pagination(count: number, perPage: number, current: number, param: 'page' | 'audio_page')}
	{#if count > perPage}
		<div class="mt-8">
			<Pagination.Root {count} {perPage} page={current} onPageChange={(p) => goToPage(param, p)}>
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
									<Pagination.Link page={p} isActive={current === p.value} />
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

		<Tabs.Root bind:value={tab} onValueChange={setTab} class="gap-6">
			<Tabs.List class="self-center">
				<Tabs.Trigger value="archives">Archives</Tabs.Trigger>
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

				{@render pagination(data.total, data.limit, data.page, 'page')}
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

				{@render pagination(data.audioTotal, data.audioLimit, data.audioPage, 'audio_page')}
			</Tabs.Content>
		</Tabs.Root>
	{/if}
</div>
