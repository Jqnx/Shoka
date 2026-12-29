<script lang="ts">
	import { Skeleton } from '$lib/components/ui/skeleton';
	import * as ContextMenu from '$lib/components/ui/context-menu/index.js';
	import ImageContextMenu from '$lib/components/ImageContextMenu.svelte';
	import ReadingListDialog from '$lib/components/ReadingListDialog.svelte';
	import { errorMessage } from '$lib/api';
	import type { ArchiveReadingList, ArchiveReadingListCollection } from '$lib/types';
	import { workKinds, type PageWorkKind } from '$lib/workKind';
	import { coverGaveUp, coverPollCount, watchCover } from '$lib/components/coverWatch.svelte';
	import { invalidateAll } from '$app/navigation';
	import { onDestroy } from 'svelte';
	import { Heart, ListPlus, Plus } from '@lucide/svelte';

	let {
		archive,
		kind = 'archive',
		alt = '',
		watch = true,
		mouseOnly = false,
		class: className = ''
	}: {
		kind?: PageWorkKind;
		/** The fields the cover URL and its placeholder depend on, and no more. */
		archive: {
			id: string;
			cover_page: number;
			thumbs_ready?: boolean;
			/**
			 * Present only when the caller really has an archive (the API's
			 * full item); artist thumbnails reuse this component for their
			 * cover image and don't pass it, so they get no favorite item.
			 */
			is_favorited?: boolean;
		};
		/** Empty by default: a cover that never arrives must not paint any text. */
		alt?: string;
		/**
		 * Whether this cover should keep the page's lists re-fetching while it is
		 * missing. Views whose data isn't a page load (the search dialog fetches
		 * its own results) would only cost the poller without ever being
		 * refreshed by it.
		 */
		watch?: boolean;
		/**
		 * Only open the image menu on a mouse right-click. The library card owns
		 * a touch hold gesture for entering selection mode, so its cover must not
		 * also treat that hold as a menu trigger.
		 */
		mouseOnly?: boolean;
		class?: string;
	} = $props();

	const workKind = $derived(workKinds[kind]);
	const apiBase = $derived(workKind.apiBase);
	const coverHref = $derived(workKind.coverSrc(archive));
	const watchKey = $derived(`${kind}:${archive.id}`);

	let coverEl = $state<HTMLImageElement | undefined>(undefined);
	let coverLoaded = $state(false);
	let coverFailed = $state(false);

	// Only true for an archive item, not the artist thumbnails that reuse this
	// component. The lists that feed artist pages don't enrich archive state,
	// so the current favorite and reading-list state is re-read when the menu
	// opens instead of trusting the prop alone.
	const hasArchiveActions = $derived(archive.is_favorited !== undefined);
	// svelte-ignore state_referenced_locally
	let favorited = $state(archive.is_favorited ?? false);
	let favoritePending = $state(false);
	// Bumped by a toggle so a slower GET cannot land afterwards and put the
	// pre-toggle value back. Favorites and reading lists have independent
	// counters so one request cannot cancel or leave the other stale.
	let favoriteRequest = 0;
	let listsRequest = 0;

	let lists = $state<ArchiveReadingList[]>([]);
	let listsLoading = $state(false);
	let listsError = $state(false);
	let listPending = $state<string | null>(null);
	let listActionError = $state<string | null>(null);
	let listDialogOpen = $state(false);
	let active = true;

	onDestroy(() => {
		active = false;
	});

	async function refreshFavorite() {
		// A toggle in flight owns the state; its response decides the outcome.
		if (favoritePending) return;

		const request = ++favoriteRequest;

		try {
			const res = await fetch(`${apiBase}/${archive.id}`);
			if (request !== favoriteRequest || !res.ok) return;

			const archiveData = (await res.json()) as { is_favorited?: boolean };
			if (request !== favoriteRequest) return;
			if (typeof archiveData.is_favorited === 'boolean') {
				favorited = archiveData.is_favorited;
			}
		} catch {
			// Keep the previous favorite state if this response was unreadable.
		}
	}

	async function refreshLists() {
		// A membership toggle in flight owns the list state; its response
		// decides the outcome. Favorites never cancel this refresh.
		if (!active || listPending !== null) return;

		const request = ++listsRequest;
		listsError = false;
		listsLoading = true;

		try {
			const res = await fetch(`${apiBase}/${archive.id}/reading-lists`);
			if (!active || request !== listsRequest) return;
			if (!res.ok) {
				listsError = true;
				return;
			}

			const listsData = (await res.json()) as ArchiveReadingListCollection;
			if (!active || request !== listsRequest) return;
			lists = listsData.items ?? [];
		} catch {
			if (active && request === listsRequest) listsError = true;
		} finally {
			if (active && request === listsRequest) listsLoading = false;
		}
	}

	function refreshActions() {
		listActionError = null;
		void refreshFavorite();
		void refreshLists();
	}

	function archiveMenuChanged(open: boolean) {
		if (open && hasArchiveActions) refreshActions();
	}

	async function toggleFavorite() {
		if (favoritePending) return;

		// Capture the value the request is based on: a refresh can land while
		// it is in flight, and flipping *its* result would invert the toggle.
		const wasFavorited = favorited;

		favoriteRequest++;
		favoritePending = true;

		try {
			const res = await fetch(`${apiBase}/${archive.id}/favorite`, {
				method: wasFavorited ? 'DELETE' : 'PUT'
			});
			if (!res.ok) return;

			favorited = !wasFavorited;
			// Refresh the page's own data (the detail page's heart, card lists).
			await invalidateAll();
		} finally {
			favoritePending = false;
		}
	}

	async function setListMembership(list: ArchiveReadingList, member: boolean) {
		if (!active || listPending !== null) return;

		listsRequest++;
		listsLoading = false;
		listPending = list.id;
		listActionError = null;
		let reloadLists = false;

		try {
			const res = await fetch(
				`/api/reading-lists/${encodeURIComponent(list.id)}/${workKind.relationSegment}/${encodeURIComponent(archive.id)}`,
				{ method: member ? 'PUT' : 'DELETE' }
			);
			if (!active) return;

			if (!res.ok) {
				list.contains = !member;
				listActionError = await errorMessage(res, 'Failed to update reading list.');
				if (!active) return;
				reloadLists = res.status === 404;
				return;
			}
		} catch {
			if (active) {
				list.contains = !member;
				listActionError = 'Failed to update reading list.';
			}
			return;
		} finally {
			if (active) {
				listPending = null;
				if (reloadLists) void refreshLists();
			}
		}

		if (!active) return;

		// The membership change is already committed. A rejected page reload is
		// a load failure, not a mutation failure, so keep the new state.
		try {
			await invalidateAll();
		} catch {
			// The existing list menu state already reflects the change.
		}
	}

	// The cover endpoint answers 404 until the thumbnail job has written the
	// page, and a failed <img> paints the browser's broken-image glyph plus its
	// alt text - which is what an un-generated cover used to look like. The
	// image therefore stays invisible until it has actually loaded, and what
	// stands in for it is a pulsing block while the backend says the archive has
	// pages without thumbnails, and nothing but its box's muted background once
	// it doesn't - either because the cover arrived, or because we stopped
	// waiting on it (see coverWatch). An archive that doesn't report readiness
	// at all gets no placeholder: we have no reason to think a cover is coming.
	const coverPlaceholder = $derived(
		!coverLoaded && archive.thumbs_ready === false && !coverGaveUp(watchKey)
	);

	// The result of one request, so it is re-armed whenever that request
	// changes: a different cover_page is a different URL, and a refreshed list
	// entry that no longer reports the archive as incomplete means the cover was
	// written since. An incomplete archive also re-arms on every completed poll:
	// its list entry says nothing new, but the poll re-fetched it, and that is
	// the only signal that the page has since been written - page 0 is generated
	// before the marker that clears thumbs_ready. Dropping the failed element is
	// what makes the re-armed cover ask again; without this it would sit on an
	// empty box (or keep pulsing) until a full page load, however stale the
	// result it kept.
	let coverRequest = '';
	// The URL the current <img> is loading, tracked apart from the request key:
	// a completed poll re-arms every still-incomplete archive even though its
	// src is unchanged. Clearing the loaded state there would hide a cover that
	// is already on screen with no new load event to reveal it again - the
	// incomplete archive keeps pulsing over a cover it has.
	let coverURL = '';
	$effect(() => {
		const url = coverHref;
		const waiting = archive.thumbs_ready === false;
		const request = `${url}:${archive.thumbs_ready}:${waiting ? coverPollCount() : ''}`;
		if (request === coverRequest) return;

		coverRequest = request;
		if (url !== coverURL) {
			coverURL = url;
			coverLoaded = false;
		}
		coverFailed = false;
	});

	// A cover served from the cache can finish loading before hydration has
	// attached the load listener, in which case that event never reaches us and
	// the image would sit on its placeholder, invisible. The element's own state
	// settles that case.
	$effect(() => {
		if (!coverEl?.complete) return;

		coverLoaded = coverEl.naturalWidth > 0;
		coverFailed = coverEl.naturalWidth === 0;
	});

	// Watched from here rather than from each grid, so the views that render a
	// single cover (the archive page) get a live one too.
	$effect(() => {
		if (archive.thumbs_ready !== false || !watch) return;

		return watchCover(watchKey);
	});
</script>

{#if coverPlaceholder}
	<!-- The default Skeleton fill is bg-muted, i.e. the same colour as the box
	     it sits on, which would hide the pulse entirely. -->
	<Skeleton class="absolute inset-0 size-full bg-muted-foreground/10" />
{/if}

<!-- Anchors and images are natively draggable: a mousedown plus the slightest
     wobble starts a drag, which fires pointercancel and kills an in-progress
     hold. -->
{#snippet archiveActions()}
	<ContextMenu.Item disabled={favoritePending} onSelect={toggleFavorite}>
		<Heart class="size-4 {favorited ? 'fill-red-500 stroke-red-500' : ''}" />
		{favoritePending ? 'Saving…' : favorited ? 'Remove from favorites' : 'Add to favorites'}
	</ContextMenu.Item>
	<ContextMenu.Separator />
	<ContextMenu.Sub>
		<ContextMenu.SubTrigger>
			<ListPlus class="size-4" />
			Reading lists
		</ContextMenu.SubTrigger>
		<ContextMenu.SubContent>
			{#if listsLoading}
				<ContextMenu.Item disabled>Loading…</ContextMenu.Item>
			{:else if listsError}
				<ContextMenu.Item disabled>Couldn't load reading lists</ContextMenu.Item>
			{:else if lists.length === 0}
				<ContextMenu.Item disabled>No reading lists yet</ContextMenu.Item>
			{:else}
				{#each lists as list (list.id)}
					<ContextMenu.CheckboxItem
						bind:checked={list.contains}
						disabled={listPending !== null}
						onCheckedChange={(checked) => void setListMembership(list, checked)}
					>
						{list.name}
					</ContextMenu.CheckboxItem>
				{/each}
			{/if}
			{#if listActionError}
				<ContextMenu.Item disabled class="text-destructive">{listActionError}</ContextMenu.Item>
			{/if}
			<ContextMenu.Separator />
			<ContextMenu.Item onSelect={() => (listDialogOpen = true)}>
				<Plus class="size-4" />
				Create new list…
			</ContextMenu.Item>
		</ContextMenu.SubContent>
	</ContextMenu.Sub>
{/snippet}

{#if !coverFailed}
	<ImageContextMenu
		src={coverHref}
		downloadName="{archive.id}-cover"
		{mouseOnly}
		onOpenChange={archiveMenuChanged}
		actions={hasArchiveActions ? archiveActions : undefined}
	>
		{#snippet trigger({ props })}
			<img
				{...props}
				bind:this={coverEl}
				src={coverHref}
				{alt}
				draggable="false"
				tabindex="-1"
				onload={() => (coverLoaded = true)}
				onerror={() => (coverFailed = true)}
				class="transition-opacity duration-300 {coverLoaded
					? 'opacity-100'
					: 'opacity-0'} {className}"
			/>
		{/snippet}
	</ImageContextMenu>
{/if}

{#if hasArchiveActions}
	<ReadingListDialog
		bind:open={listDialogOpen}
		{kind}
		itemId={archive.id}
		returnFocusTo={() =>
			coverEl?.closest<HTMLElement>('a[href], a[role="checkbox"], a') ?? coverEl ?? null}
	/>
{/if}
