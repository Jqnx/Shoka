<script lang="ts">
	import * as Pagination from '$lib/components/ui/pagination';
	import * as Sidebar from '$lib/components/ui/sidebar';
	import * as Select from '$lib/components/ui/select';
	import AudioCard from '$lib/components/AudioCard.svelte';
	import AudioSidebar from '$lib/components/AudioSidebar.svelte';
	import FiltersTrigger from '$lib/components/FiltersTrigger.svelte';
	import BulkEditAudioDialog from '$lib/components/BulkEditAudioDialog.svelte';
	import { libraryView } from '$lib/libraryView.svelte';
	import { Button } from '$lib/components/ui/button';
	import * as DropdownMenu from '$lib/components/ui/dropdown-menu';
	import {
		AudioLines,
		CheckSquare,
		Square,
		Ellipsis,
		Check,
		RotateCcw,
		Shuffle,
		LayoutGrid,
		List,
		ArrowDown,
		ArrowUp
	} from '@lucide/svelte';
	import { enhance } from '$app/forms';
	import type { ActionResult } from '@sveltejs/kit';
	import type { ActionData, PageData } from './$types';
	import { cn } from '$lib/utils.js';
	import { goto, afterNavigate } from '$app/navigation';
	import { resolve } from '$app/paths';
	import { page } from '$app/state';
	import { can } from '$lib/auth/permissions';
	import { SvelteSet } from 'svelte/reactivity';

	type AudioPageData = Extract<PageData, { kind: 'audio' }>;

	let { data, form }: { data: AudioPageData; form: ActionData } = $props();

	const canEdit = $derived(can(page.data.user, { audio: ['update'] }));

	const shuffleHref = $derived.by(() => {
		const params = new URLSearchParams(page.url.searchParams);
		params.set('shuffle', '1');
		return resolve(`${page.url.pathname}?${params}`);
	});

	let selectionMode = $state(false);
	let bulkPending = $state(false);
	const selectedIds = new SvelteSet<string>();

	// Selection is per-view: ids from a page you've navigated away from would
	// stay selected but invisible, so any navigation (paging, filtering)
	// resets it rather than hiding state from the user.
	afterNavigate((nav) => {
		if (nav.type === 'goto') window.scrollTo({ top: 0, behavior: 'smooth' });
		exitSelection();
	});

	const selectedCount = $derived(selectedIds.size);
	// Ordered by how the grid shows them, so the hidden inputs (and the
	// backend's per-id failure list) line up with what the user sees.
	const selectedWorks = $derived(data.audio.filter((w) => selectedIds.has(w.id)));
	const selectedList = $derived(selectedWorks.map((w) => w.id));

	const BULK_LABELS: Record<string, string> = {
		markPlayed: 'marked as finished',
		markUnplayed: 'marked as unplayed',
		audioEdit: 'updated'
	};
	const allSelected = $derived(data.audio.length > 0 && selectedCount === data.audio.length);

	const DEFAULT_SORT = 'title_asc';

	const sortValue = $derived(data.filters.sort || DEFAULT_SORT);
	const sortLabel = $derived(
		data.sortOptions.find((opt) => opt.value === sortValue)?.display_name ?? 'Sort'
	);

	function updateParam(name: string, value: string | null) {
		const params = new URLSearchParams(page.url.searchParams);
		if (value === null) params.delete(name);
		else params.set(name, value);
		params.delete('page');
		goto(resolve(`${page.url.pathname}?${params}`), { noScroll: true, keepFocus: true });
	}

	type ColumnSort = 'desc' | 'asc';

	function columnSort(desc: string, asc: string): ColumnSort | null {
		if (sortValue === desc) return 'desc';
		if (sortValue === asc) return 'asc';
		return null;
	}

	function cycleColumnSort(desc: string, asc: string) {
		const direction = columnSort(desc, asc);
		if (direction === null) updateParam('sort', desc);
		else if (direction === 'desc') updateParam('sort', asc === DEFAULT_SORT ? null : asc);
		else if (asc === DEFAULT_SORT) updateParam('sort', desc);
		else updateParam('sort', null);
	}

	function exitSelection() {
		selectionMode = false;
		selectedIds.clear();
	}

	function startSelection(id: string) {
		selectionMode = true;
		selectedIds.add(id);
	}

	function toggleSelection(id: string) {
		if (selectedIds.has(id)) selectedIds.delete(id);
		else selectedIds.add(id);
		// Emptying the selection leaves selection mode with nothing to act on,
		// so drop straight back to normal browsing. Handled here rather than in
		// an $effect so it can't race startSelection, which flips the mode on
		// before the first id lands.
		if (selectedIds.size === 0) exitSelection();
	}

	function selectAll() {
		selectedIds.clear();
		for (const work of data.audio) selectedIds.add(work.id);
	}

	// Shared enhance handler for the dropdown's bulk forms: every one of them
	// acts on the current selection and is done with it afterwards - but only
	// on success. A failed action keeps bulkPending set until the list has
	// actually refreshed, and leaves the selection intact so the user can
	// retry without rebuilding it.
	function bulkSubmit() {
		bulkPending = true;
		return async ({ result, update }: { result: ActionResult; update: () => Promise<void> }) => {
			await update();
			bulkPending = false;
			if (result.type !== 'failure') {
				exitSelection();
			}
		};
	}

	function handleKeydown(e: KeyboardEvent) {
		if (e.key === 'Escape' && selectionMode) exitSelection();
	}
</script>

{#snippet sortHeader(label: string, desc: string, asc: string, alignEnd = false)}
	{@const direction = columnSort(desc, asc)}
	<button
		type="button"
		class={cn(
			'flex w-full min-w-0 items-center gap-1 rounded-sm text-left hover:text-foreground focus-visible:ring-1 focus-visible:ring-ring focus-visible:outline-none',
			alignEnd ? 'justify-end' : 'justify-start',
			direction ? 'text-foreground' : ''
		)}
		aria-label={`Sort by ${label}${
			direction ? `, currently ${direction === 'desc' ? 'descending' : 'ascending'}` : ''
		}`}
		onclick={() => cycleColumnSort(desc, asc)}
	>
		<span class="truncate">{label}</span>
		{#if direction === 'desc'}
			<ArrowDown class="size-3 shrink-0" aria-hidden="true" />
		{:else if direction === 'asc'}
			<ArrowUp class="size-3 shrink-0" aria-hidden="true" />
		{/if}
	</button>
{/snippet}

{#snippet bulkItem(action: string, label: string, Icon: typeof Check, played?: string)}
	<form method="POST" {action} use:enhance={bulkSubmit}>
		{#each selectedList as id (id)}
			<input type="hidden" name="ids" value={id} />
		{/each}
		{#if played !== undefined}
			<input type="hidden" name="played" value={played} />
		{/if}
		<DropdownMenu.Item disabled={bulkPending}>
			{#snippet child({ props })}
				<button type="submit" {...props} class={cn(props.class as string, 'w-full')}>
					<Icon />
					{label}
				</button>
			{/snippet}
		</DropdownMenu.Item>
	</form>
{/snippet}

<svelte:window onkeydown={handleKeydown} />

<svelte:head>
	<title>{data.library.name} | Shoka</title>
</svelte:head>

<Sidebar.Provider open={false}>
	<Sidebar.Inset class="bg-transparent">
		<div class="flex flex-wrap items-center justify-between gap-2 px-4 py-3 sm:px-6">
			<div>
				{#if selectionMode}
					<h1 class="text-base font-semibold">
						{selectedCount}
						{selectedCount === 1 ? 'work' : 'works'} selected
					</h1>
					<p class="text-sm text-muted-foreground">Press Esc to exit.</p>
				{:else}
					<h1 class="text-base font-semibold">{data.library.name}</h1>
					<p class="text-sm text-muted-foreground">
						{data.total}
						{data.total === 1 ? 'work' : 'works'} found
					</p>
				{/if}
			</div>

			<div class="flex flex-wrap items-center gap-2">
				{#if selectionMode}
					{#if canEdit}
						<BulkEditAudioDialog
							ids={selectedList}
							languages={data.languages}
							allArtists={data.artists}
							allTags={data.tags}
							allCircles={data.allCircles}
							allVoiceActors={data.voiceActors}
							onDone={exitSelection}
						/>
					{/if}

					<DropdownMenu.Root>
						<DropdownMenu.Trigger>
							{#snippet child({ props })}
								<Button {...props} variant="outline" size="sm" disabled={bulkPending}>
									<Ellipsis class="size-3.5" />
									<span class="sr-only">More actions</span>
								</Button>
							{/snippet}
						</DropdownMenu.Trigger>
						<DropdownMenu.Content align="end" class="min-w-44">
							{@render bulkItem('?/bulkAudioPlayed', 'Mark as finished', Check, 'true')}
							{@render bulkItem('?/bulkAudioPlayed', 'Mark as unplayed', RotateCcw, 'false')}
						</DropdownMenu.Content>
					</DropdownMenu.Root>

					<Button
						variant="outline"
						size="sm"
						class="gap-1.5"
						onclick={() => (allSelected ? exitSelection() : selectAll())}
					>
						{#if allSelected}
							<Square class="size-3.5" />
							Unselect all
						{:else}
							<CheckSquare class="size-3.5" />
							Select all
						{/if}
					</Button>
				{:else}
					{#if data.total > 0}
						<Button
							href={shuffleHref}
							variant="outline"
							size="sm"
							class="h-8 gap-1.5"
							aria-label="Shuffle"
							data-sveltekit-preload-data="tap"
						>
							<Shuffle class="size-3.5" />
						</Button>
					{/if}

					<Select.Root
						type="single"
						value={sortValue}
						onValueChange={(v) => updateParam('sort', v)}
					>
						<Select.Trigger class="h-8 w-[190px]">
							{sortLabel}
						</Select.Trigger>
						<Select.Content>
							<Select.Group>
								<Select.Label>Sort</Select.Label>
								{#each data.sortOptions as opt (opt.value)}
									<Select.Item value={opt.value} label={opt.display_name}>
										{opt.display_name}
									</Select.Item>
								{/each}
							</Select.Group>
						</Select.Content>
					</Select.Root>

					<div
						class="inline-flex items-center gap-0.5 rounded-md border border-border p-0.5"
						role="group"
						aria-label="View layout"
					>
						<Button
							variant={libraryView.view === 'grid' ? 'secondary' : 'ghost'}
							size="icon-sm"
							aria-label="Grid view"
							aria-pressed={libraryView.view === 'grid'}
							onclick={() => libraryView.set('grid')}
						>
							<LayoutGrid class="size-3.5" />
						</Button>
						<Button
							variant={libraryView.view === 'list' ? 'secondary' : 'ghost'}
							size="icon-sm"
							aria-label="List view"
							aria-pressed={libraryView.view === 'list'}
							onclick={() => libraryView.set('list')}
						>
							<List class="size-3.5" />
						</Button>
					</div>

					<FiltersTrigger />
				{/if}
			</div>
		</div>

		{#if form?.action && BULK_LABELS[form.action]}
			<div class="px-4 sm:px-6">
				{#if form.success}
					<p class="text-sm text-muted-foreground">
						{form.succeeded} of {form.requested}
						{form.requested === 1 ? 'work' : 'works'}
						{BULK_LABELS[form.action]}{form.failed > 0 ? ` · ${form.failed} failed` : ''}.
					</p>
				{/if}
			</div>
		{:else if form?.error}
			<div class="px-4 sm:px-6">
				<p class="text-sm text-destructive">{form.error}</p>
			</div>
		{/if}

		<div class="px-4 py-4 sm:px-6">
			{#if data.audio.length === 0}
				<div class="flex flex-col items-center justify-center py-24 text-center">
					<AudioLines class="mb-3 size-10 text-muted-foreground/40" />
					<p class="text-base font-medium text-foreground">No audio found</p>
				</div>
			{:else}
				{#if libraryView.view === 'list' && !selectionMode}
					<div
						class="mb-1 grid grid-cols-[48px_minmax(0,1fr)_72px] items-center gap-x-3 border border-transparent border-b-border px-2 pb-1.5 text-xs font-medium text-muted-foreground md:grid-cols-[48px_minmax(0,1.5fr)_minmax(0,1.1fr)_72px_80px] lg:grid-cols-[48px_minmax(0,1.8fr)_minmax(0,1.2fr)_minmax(0,1fr)_72px_80px_56px]"
					>
						<span></span>
						{@render sortHeader('Title', 'title_desc', 'title_asc')}
						<div class="hidden min-w-0 md:block">
							{@render sortHeader('Circle', 'circle_desc', 'circle_asc')}
						</div>
						<div class="hidden min-w-0 lg:block">
							{@render sortHeader('Language', 'language_desc', 'language_asc')}
						</div>
						{@render sortHeader('Duration', 'duration_desc', 'duration_asc', true)}
						<div class="hidden min-w-0 md:block">
							{@render sortHeader('Status', 'status_desc', 'status_asc')}
						</div>
						<div class="hidden min-w-0 lg:block">
							{@render sortHeader('Rating', 'rating_desc', 'rating_asc', true)}
						</div>
					</div>
				{/if}
				<div
					class={libraryView.view === 'grid'
						? 'grid grid-cols-1 gap-4 sm:grid-cols-2 lg:grid-cols-3 2xl:grid-cols-4'
						: 'flex flex-col gap-1'}
				>
					{#each data.audio as work (work.id)}
						<AudioCard
							audio={work}
							layout={libraryView.view}
							{selectionMode}
							selected={selectedIds.has(work.id)}
							onLongPress={startSelection}
							onToggle={toggleSelection}
						/>
					{/each}
				</div>
			{/if}

			{#if data.total > data.limit}
				<div class="mt-8">
					<Pagination.Root
						count={data.total}
						perPage={data.limit}
						page={data.page}
						onPageChange={(p) => {
							const params = new URLSearchParams(page.url.searchParams);
							params.set('page', String(p));
							goto(resolve(`${page.url.pathname}?${params}`), { noScroll: true });
						}}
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
		</div>
	</Sidebar.Inset>

	<AudioSidebar
		filters={data.filters}
		artists={data.artists}
		tags={data.tags}
		circles={data.allCircles}
		voiceActors={data.voiceActors}
	/>
</Sidebar.Provider>
