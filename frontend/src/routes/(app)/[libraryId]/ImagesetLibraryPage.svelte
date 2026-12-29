<script lang="ts">
	import * as Sidebar from '$lib/components/ui/sidebar';
	import * as Select from '$lib/components/ui/select';
	import { Combobox, MultiCombobox } from '$lib/components/ui/combobox';
	import LibraryCardGrid from '$lib/components/LibraryCardGrid.svelte';
	import LibraryToolbar from '$lib/components/LibraryToolbar.svelte';
	import ListPagination from '$lib/components/ListPagination.svelte';
	import { Button } from '$lib/components/ui/button';
	import { Images, Search } from '@lucide/svelte';
	import {
		ANY_FILTER,
		DEFAULT_SORT,
		RATING_VALUES,
		READ_STATUS_OPTIONS,
		currentShuffleHref,
		goToListPage,
		ratingLabel as formatRatingLabel,
		readStatusLabel as formatReadStatusLabel,
		updateListMultiParam,
		updateListParam
	} from '$lib/listFilters';
	import type { PageData } from './$types';

	type ImagesetPageData = Extract<PageData, { kind: 'imageset' }>;

	let { data }: { data: ImagesetPageData } = $props();

	// The input is editable locally, but every navigation resets unsent text to
	// the query the loaded results actually used.
	let searchQuery = $derived(data.filters.q);

	const sortValue = $derived(data.filters.sort || DEFAULT_SORT);
	const sortLabel = $derived(
		data.sortOptions.find((opt) => opt.value === sortValue)?.display_name ?? 'Sort'
	);
	const shuffleHref = $derived.by(currentShuffleHref);
	const artistOptions = $derived(data.artists.map((artist) => ({ value: artist, label: artist })));
	const tagOptions = $derived(data.tags.map((tag) => ({ value: tag, label: tag })));
	const ratingLabel = $derived(formatRatingLabel(data.filters.rating));
	const readStatusLabel = $derived(formatReadStatusLabel(data.filters.read_status));

	function submitSearch(event: SubmitEvent) {
		event.preventDefault();
		updateListParam('q', searchQuery.trim());
	}
</script>

<svelte:head>
	<title>{data.library.name} | Shoka</title>
</svelte:head>

<Sidebar.Provider open={false}>
	<Sidebar.Inset class="bg-transparent">
		<div class="flex flex-wrap items-center justify-between gap-2 px-4 py-3 sm:px-6">
			<div>
				<h1 class="flex items-center gap-2 text-base font-semibold">
					<Images class="size-4" />
					{data.library.name}
				</h1>
				<p class="text-sm text-muted-foreground">
					{data.total}
					{data.total === 1 ? 'image set' : 'image sets'} found
				</p>
			</div>

			<div class="flex flex-wrap items-center gap-2">
				<LibraryToolbar
					total={data.total}
					{shuffleHref}
					sortOptions={data.sortOptions}
					{sortValue}
					{sortLabel}
					onSortChange={(v) => updateListParam('sort', v)}
				/>
			</div>
		</div>

		<div class="flex flex-wrap items-end gap-3 px-4 pb-3 sm:px-6">
			<form class="flex min-w-56 flex-1 items-center gap-2" onsubmit={submitSearch}>
				<div class="relative flex-1">
					<Search
						class="pointer-events-none absolute top-1/2 left-2.5 size-4 -translate-y-1/2 text-muted-foreground"
					/>
					<input
						name="q"
						bind:value={searchQuery}
						placeholder="Search image sets..."
						class="h-9 w-full rounded-md border border-input bg-transparent pr-3 pl-8 text-sm outline-none focus-visible:ring-1 focus-visible:ring-ring"
					/>
				</div>
				<Button type="submit" variant="outline" size="sm">Search</Button>
			</form>

			<div class="w-40">
				<MultiCombobox
					options={artistOptions}
					value={data.filters.artist}
					onValueChange={(v) => updateListMultiParam('artist', v)}
					placeholder="Artists"
					searchPlaceholder="Search artists..."
					emptyText="No artists found."
				/>
			</div>
			<div class="w-40">
				<MultiCombobox
					options={tagOptions}
					value={data.filters.tag}
					onValueChange={(v) => updateListMultiParam('tag', v)}
					placeholder="Tags"
					searchPlaceholder="Search tags..."
					emptyText="No tags found."
				/>
			</div>
			<div class="w-36">
				<Combobox
					options={RATING_VALUES.map((v) => ({
						value: v,
						label: v === ANY_FILTER ? 'Any rating' : formatRatingLabel(v)
					}))}
					value={data.filters.rating || ANY_FILTER}
					onValueChange={(v) => updateListParam('rating', v)}
					placeholder={ratingLabel}
					searchPlaceholder="Filter rating..."
				/>
			</div>
			<div class="w-40">
				<Select.Root
					type="single"
					value={data.filters.read_status || ANY_FILTER}
					onValueChange={(v) => updateListParam('read_status', v)}
				>
					<Select.Trigger class="w-full">{readStatusLabel}</Select.Trigger>
					<Select.Content>
						{#each READ_STATUS_OPTIONS as opt (opt.value)}
							<Select.Item value={opt.value} label={opt.label}>{opt.label}</Select.Item>
						{/each}
					</Select.Content>
				</Select.Root>
			</div>
		</div>

		<div class="px-4 py-4 sm:px-6">
			{#if data.imagesets.length === 0}
				<div class="flex flex-col items-center justify-center py-24 text-center">
					<Images class="mb-3 size-10 text-muted-foreground/40" />
					<p class="text-base font-medium text-foreground">No image sets found</p>
				</div>
			{:else}
				<LibraryCardGrid items={data.imagesets} kind="imageset" lift={false} />
			{/if}

			<ListPagination
				count={data.total}
				perPage={data.limit}
				page={data.page}
				onPageChange={goToListPage}
			/>
		</div>
	</Sidebar.Inset>
</Sidebar.Provider>
