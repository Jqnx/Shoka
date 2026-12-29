<script lang="ts">
	import * as Sidebar from '$lib/components/ui/sidebar';
	import * as Select from '$lib/components/ui/select';
	import LibraryCardGrid from '$lib/components/LibraryCardGrid.svelte';
	import LibraryToolbar from '$lib/components/LibraryToolbar.svelte';
	import ListPagination from '$lib/components/ListPagination.svelte';
	import ArchivesSidebar from '$lib/components/ArchivesSidebar.svelte';
	import FiltersTrigger from '$lib/components/FiltersTrigger.svelte';
	import { Button } from '$lib/components/ui/button';
	import * as DropdownMenu from '$lib/components/ui/dropdown-menu';
	import * as AlertDialog from '$lib/components/ui/alert-dialog';
	import BulkEditDialog from '$lib/components/BulkEditDialog.svelte';
	import ReadingListDialog from '$lib/components/ReadingListDialog.svelte';
	import { libraryView } from '$lib/libraryView.svelte';
	import {
		DEFAULT_SORT,
		currentShuffleHref,
		goToListPage,
		updateListParam
	} from '$lib/listFilters';
	import {
		Search,
		CheckSquare,
		Square,
		Ellipsis,
		Check,
		RotateCcw,
		Sparkles,
		ListPlus,
		ArrowDown,
		ArrowUp
	} from '@lucide/svelte';
	import { enhance } from '$app/forms';
	import type { ActionResult } from '@sveltejs/kit';
	import type { ActionData, PageData } from './$types';
	import { cn } from '$lib/utils.js';
	import { afterNavigate } from '$app/navigation';
	import { page } from '$app/state';
	import { can } from '$lib/auth/permissions';
	import { SvelteSet } from 'svelte/reactivity';

	type ArchivePageData = Extract<PageData, { kind: 'archive' }>;

	let { data, form }: { data: ArchivePageData; form: ActionData } = $props();

	const canEdit = $derived(can(page.data.user, { archive: ['update'] }));

	const shuffleHref = $derived.by(currentShuffleHref);
	const canFetchMetadata = $derived(can(page.data.user, { metadata: ['fetch'] }));

	let selectionMode = $state(false);
	let bulkPending = $state(false);
	const selectedIds = new SvelteSet<string>();

	// Selection is per-view: ids from a page you've navigated away from would
	// stay selected but invisible, so any navigation (paging, filtering,
	// sorting) resets it rather than hiding state from the user.
	afterNavigate((nav) => {
		if (nav.type === 'goto') window.scrollTo({ top: 0, behavior: 'smooth' });
		exitSelection();
	});

	// Ordered by how the grid shows them, so the hidden inputs (and the
	// backend's per-id failure list) line up with what the user sees.
	const selectedArchives = $derived(data.archives.filter((a) => selectedIds.has(a.id)));
	const selectedList = $derived(selectedArchives.map((a) => a.id));
	const selectedCount = $derived(selectedArchives.length);

	let identifyOpen = $state(false);
	let readingListsOpen = $state(false);
	let pageHeader = $state<HTMLElement | null>(null);
	let bulkActionsTrigger = $state<HTMLElement | null>(null);

	// '' submits no source at all, which is what the backend reads as "run the
	// normal priority-ordered pipeline".
	const ALL_SOURCES = '';
	let identifySource = $state(ALL_SOURCES);

	// Lowest priority number first, matching the order the pipeline itself
	// would try them in.
	const sourceOptions = $derived([...data.metadataSources].sort((a, b) => a.priority - b.priority));
	const identifySourceLabel = $derived(
		identifySource === ALL_SOURCES ? 'All sources' : identifySource
	);

	const BULK_LABELS: Record<string, string> = {
		markRead: 'marked as read',
		markUnread: 'marked as unread',
		identify: 'queued for identification',
		edit: 'updated'
	};
	const allSelected = $derived(data.archives.length > 0 && selectedCount === data.archives.length);

	function exitSelection() {
		selectionMode = false;
		readingListsOpen = false;
		identifyOpen = false;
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
		if (selectedArchives.length === 0) exitSelection();
	}

	function selectAll() {
		selectedIds.clear();
		for (const a of data.archives) selectedIds.add(a.id);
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
		if (e.defaultPrevented) return;
		if (e.key === 'Escape' && selectionMode) exitSelection();
	}

	const sortValue = $derived(data.filters.sort || DEFAULT_SORT);
	const sortLabel = $derived(
		data.sortOptions.find((opt) => opt.value === sortValue)?.display_name ?? 'Sort'
	);

	type ColumnSort = 'desc' | 'asc';

	function columnSort(desc: string, asc: string): ColumnSort | null {
		if (sortValue === desc) return 'desc';
		if (sortValue === asc) return 'asc';
		return null;
	}

	function cycleColumnSort(desc: string, asc: string) {
		const direction = columnSort(desc, asc);
		if (direction === null) updateListParam('sort', desc);
		else if (direction === 'desc') updateListParam('sort', asc === DEFAULT_SORT ? null : asc);
		else if (asc === DEFAULT_SORT) updateListParam('sort', desc);
		else updateListParam('sort', null);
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

{#snippet bulkItem(action: string, label: string, Icon: typeof Check, read?: string)}
	<form method="POST" {action} use:enhance={bulkSubmit}>
		{#each selectedList as id (id)}
			<input type="hidden" name="ids" value={id} />
		{/each}
		{#if read !== undefined}
			<input type="hidden" name="read" value={read} />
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
		<div
			bind:this={pageHeader}
			tabindex="-1"
			class="flex flex-wrap items-center justify-between gap-2 px-4 py-3 sm:px-6"
		>
			<div>
				{#if selectionMode}
					<h1 class="text-base font-semibold">
						{selectedCount}
						{selectedCount === 1 ? 'archive' : 'archives'} selected
					</h1>
					<p class="text-sm text-muted-foreground">Press Esc to exit.</p>
				{:else}
					<h1 class="text-base font-semibold">{data.library.name}</h1>
					<p class="text-sm text-muted-foreground">
						{data.total}
						{data.total === 1 ? 'archive' : 'archives'} found
					</p>
				{/if}
			</div>

			<div class="flex flex-wrap items-center gap-2">
				{#if selectionMode}
					{#if canEdit}
						<BulkEditDialog
							ids={selectedList}
							categories={data.categories}
							languages={data.languages}
							allArtists={data.artists}
							allTags={data.tags}
							allCharacters={data.characters}
							allParodies={data.parodies}
							allCircles={data.allCircles}
							onDone={exitSelection}
						/>
					{/if}

					<DropdownMenu.Root>
						<DropdownMenu.Trigger>
							{#snippet child({ props })}
								<Button
									{...props}
									bind:ref={bulkActionsTrigger}
									variant="outline"
									size="sm"
									disabled={bulkPending}
								>
									<Ellipsis class="size-3.5" />
									<span class="sr-only">More actions</span>
								</Button>
							{/snippet}
						</DropdownMenu.Trigger>
						<DropdownMenu.Content align="end" class="min-w-44">
							<DropdownMenu.Item disabled={bulkPending} onSelect={() => (readingListsOpen = true)}>
								<ListPlus />
								Add to reading list
							</DropdownMenu.Item>
							<DropdownMenu.Separator />
							{@render bulkItem('?/bulkProgress', 'Mark as read', Check, 'true')}
							{@render bulkItem('?/bulkProgress', 'Mark as unread', RotateCcw, 'false')}
							{#if canFetchMetadata}
								<DropdownMenu.Separator />
								<DropdownMenu.Item disabled={bulkPending} onSelect={() => (identifyOpen = true)}>
									<Sparkles />
									Identify
								</DropdownMenu.Item>
							{/if}
						</DropdownMenu.Content>
					</DropdownMenu.Root>

					<AlertDialog.Root
						bind:open={identifyOpen}
						onOpenChange={(v) => {
							if (v) identifySource = ALL_SOURCES;
						}}
					>
						<AlertDialog.Content class="sm:max-w-lg">
							<AlertDialog.Header>
								<AlertDialog.Title>
									Identify {selectedCount}
									{selectedCount === 1 ? 'archive' : 'archives'}?
								</AlertDialog.Title>
								<AlertDialog.Description>
									Metadata is written straight to these archives — there's no per-archive
									confirmation and no undo. Existing values may be overwritten.
								</AlertDialog.Description>
							</AlertDialog.Header>

							<div class="flex flex-col gap-1.5">
								<span class="text-sm font-medium">Source</span>
								<Select.Root
									type="single"
									value={identifySource}
									onValueChange={(v) => (identifySource = v)}
								>
									<Select.Trigger class="w-full">{identifySourceLabel}</Select.Trigger>
									<Select.Content>
										<Select.Item value={ALL_SOURCES} label="All sources">All sources</Select.Item>
										{#each sourceOptions as source (source.name)}
											<Select.Item
												value={source.name}
												label={source.name}
												disabled={!source.enabled}
											>
												{source.name}{source.enabled ? '' : ' (disabled)'}
											</Select.Item>
										{/each}
									</Select.Content>
								</Select.Root>
								<p class="text-xs text-muted-foreground">
									{identifySource === ALL_SOURCES
										? 'Runs every enabled source in priority order, each filling gaps the last left.'
										: `Runs only ${identifySource}; nothing else is tried if it finds nothing.`}
								</p>
							</div>

							<div class="max-h-56 overflow-y-auto rounded-lg border border-border">
								<ul class="divide-y divide-border text-sm">
									{#each selectedArchives as archive (archive.id)}
										<li class="truncate px-2.5 py-1.5" title={archive.title}>{archive.title}</li>
									{/each}
								</ul>
							</div>

							<form method="POST" action="?/bulkIdentify" use:enhance={bulkSubmit}>
								{#each selectedList as id (id)}
									<input type="hidden" name="ids" value={id} />
								{/each}
								<input type="hidden" name="source" value={identifySource} />
								<AlertDialog.Footer>
									<AlertDialog.Cancel type="button">Cancel</AlertDialog.Cancel>
									<AlertDialog.Action type="submit" disabled={bulkPending}>
										{bulkPending ? 'Queuing…' : `Identify ${selectedCount}`}
									</AlertDialog.Action>
								</AlertDialog.Footer>
							</form>
						</AlertDialog.Content>
					</AlertDialog.Root>

					<ReadingListDialog
						bind:open={readingListsOpen}
						itemIds={selectedList}
						onAdded={exitSelection}
						returnFocusTo={() =>
							bulkActionsTrigger?.isConnected ? bulkActionsTrigger : pageHeader}
					/>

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
					<LibraryToolbar
						total={data.total}
						{shuffleHref}
						sortOptions={data.sortOptions}
						{sortValue}
						{sortLabel}
						onSortChange={(v) => updateListParam('sort', v)}
					/>

					<FiltersTrigger />
				{/if}
			</div>
		</div>

		{#if form?.action && BULK_LABELS[form.action]}
			<div class="px-4 sm:px-6">
				{#if form.success}
					<p class="text-sm text-muted-foreground">
						{form.succeeded} of {form.requested}
						{form.requested === 1 ? 'archive' : 'archives'}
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
			{#if data.archives.length === 0}
				<div class="flex flex-col items-center justify-center py-24 text-center">
					<Search class="mb-3 size-10 text-muted-foreground/40" />
					<p class="text-base font-medium text-foreground">No archives found</p>
				</div>
			{:else}
				{#if libraryView.view === 'list' && !selectionMode}
					<div
						class="mb-1 grid grid-cols-[32px_minmax(0,1fr)_56px] items-center gap-x-3 border border-transparent px-2 pb-1.5 text-xs font-medium text-muted-foreground md:grid-cols-[32px_minmax(0,1.6fr)_minmax(0,1.1fr)_56px_88px] lg:grid-cols-[32px_minmax(0,1.6fr)_minmax(0,1.1fr)_minmax(0,1.1fr)_56px_88px_56px] xl:grid-cols-[32px_minmax(0,1.8fr)_minmax(0,1.2fr)_minmax(0,1fr)_minmax(0,1fr)_56px_72px_56px]"
					>
						<span></span>
						{@render sortHeader('Title', 'title_desc', 'title_asc')}
						<div class="hidden min-w-0 md:block">
							{@render sortHeader('Artists', 'artists_desc', 'artists_asc')}
						</div>
						<div class="hidden min-w-0 lg:block">
							{@render sortHeader('Category', 'category_desc', 'category_asc')}
						</div>
						<div class="hidden min-w-0 xl:block">
							{@render sortHeader('Language', 'language_desc', 'language_asc')}
						</div>
						{@render sortHeader('Pages', 'page_count_desc', 'page_count_asc', true)}
						<div class="hidden min-w-0 md:block">
							{@render sortHeader('Progress', 'progress_desc', 'progress_asc')}
						</div>
						<div class="hidden min-w-0 lg:block">
							{@render sortHeader('Rating', 'rating_desc', 'rating_asc', true)}
						</div>
					</div>
				{/if}
				<LibraryCardGrid
					items={data.archives}
					{selectionMode}
					isSelected={(id) => selectedIds.has(id)}
					onLongPress={startSelection}
					onToggle={toggleSelection}
				/>
			{/if}

			<ListPagination
				count={data.total}
				perPage={data.limit}
				page={data.page}
				onPageChange={goToListPage}
			/>
		</div>
	</Sidebar.Inset>

	<ArchivesSidebar
		filters={data.filters}
		artists={data.artists}
		tags={data.tags}
		characters={data.characters}
		parodies={data.parodies}
		allCircles={data.allCircles}
		categories={data.categories}
		languages={data.languages}
	/>
</Sidebar.Provider>
