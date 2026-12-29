<script lang="ts">
	import { SvelteSet } from 'svelte/reactivity';
	import { resolve } from '$app/paths';
	import { Skeleton } from '$lib/components/ui/skeleton';
	import ImageContextMenu from '$lib/components/ImageContextMenu.svelte';
	import * as ContextMenu from '$lib/components/ui/context-menu/index.js';
	import { Heart, ImageOff, ImagePlus } from '@lucide/svelte';
	import { workKinds, type PageWorkKind } from '$lib/workKind';

	let {
		itemId,
		kind,
		pageCount,
		thumbsReady,
		coverPage: initialCoverPage,
		canSetCover,
		canGenerateThumbnails
	}: {
		itemId: string;
		kind: PageWorkKind;
		pageCount: number;
		thumbsReady: boolean;
		coverPage: number;
		canSetCover: boolean;
		canGenerateThumbnails: boolean;
	} = $props();

	const workKind = $derived(workKinds[kind]);
	const apiBase = $derived(workKind.apiBase);
	const pageHrefPrefix = $derived(workKind.detailPath);

	const readyIndexes = new SvelteSet<number>();
	const favoritePages = new SvelteSet<number>();
	const pendingFavoriteToggles = new Map<number, boolean>();
	const favoritePending = new SvelteSet<string>();
	let favoriteLoad = 0;
	let genError = $state<string | null>(null);

	let coverPage = $derived(initialCoverPage);
	let coverError = $state<string | null>(null);

	async function setCover(index: number) {
		coverError = null;
		try {
			const res = await fetch(`${apiBase}/${itemId}/cover`, {
				method: 'PUT',
				headers: { 'content-type': 'application/json' },
				body: JSON.stringify({ page: index })
			});
			if (!res.ok) {
				coverError = 'Failed to set cover.';
				return;
			}
			coverPage = index;
		} catch {
			coverError = 'Failed to set cover.';
		}
	}

	$effect(() => {
		const item = itemId;
		const version = ++favoriteLoad;

		favoritePages.clear();
		pendingFavoriteToggles.clear();

		fetch(`${apiBase}/${item}/favorite-pages`)
			.then((res) => (res.ok ? res.json() : { indices: [] }))
			.then((data: { indices?: number[] }) => {
				if (version !== favoriteLoad) return;

				const indices = new Set(data.indices ?? []);
				for (const [index, favorited] of pendingFavoriteToggles) {
					if (favorited) indices.add(index);
					else indices.delete(index);
				}

				favoritePages.clear();
				for (const index of indices) favoritePages.add(index);
			})
			.catch(() => {
				// Best-effort: the menu simply starts with nothing marked.
			});
	});

	async function toggleFavorite(index: number) {
		const item = itemId;
		const key = `${item}:${index}`;
		if (favoritePending.has(key)) return;

		favoritePending.add(key);

		const wasFavorited = favoritePages.has(index);
		pendingFavoriteToggles.set(index, !wasFavorited);

		if (wasFavorited) favoritePages.delete(index);
		else favoritePages.add(index);

		try {
			let ok = false;
			try {
				const res = await fetch(workKind.pageFavoriteEndpoint(item, index), {
					method: wasFavorited ? 'DELETE' : 'PUT'
				});
				ok = res.ok;
			} catch {
				ok = false;
			}

			if (ok) return;

			if (item !== itemId) return;
			if (pendingFavoriteToggles.get(index) !== !wasFavorited) return;
			pendingFavoriteToggles.delete(index);
			revertFavorite(index, wasFavorited);
		} finally {
			favoritePending.delete(key);
		}
	}

	function revertFavorite(index: number, wasFavorited: boolean) {
		if (wasFavorited) favoritePages.add(index);
		else favoritePages.delete(index);
	}

	$effect(() => {
		readyIndexes.clear();
		genError = null;

		if (thumbsReady) {
			for (let i = 0; i < pageCount; i++) readyIndexes.add(i);
			return;
		}

		if (canGenerateThumbnails) {
			fetch(`${apiBase}/${itemId}/thumbnails`, { method: 'POST' }).catch(() => {});
		}

		const source = new EventSource(`${apiBase}/${itemId}/thumbnails/events`);

		source.addEventListener('ready', (e) => {
			const payload = JSON.parse((e as MessageEvent).data) as { index: number };
			readyIndexes.add(payload.index);
		});

		source.addEventListener('done', (e) => {
			const payload = JSON.parse((e as MessageEvent).data) as { done: boolean; error?: string };
			if (payload.error) genError = payload.error;
			source.close();
		});

		source.onerror = () => {
			if (source.readyState === EventSource.CLOSED) {
				source.close();
			}
		};

		return () => source.close();
	});

	const pages = $derived(Array.from({ length: pageCount }, (_, i) => i));
</script>

<div>
	<h2 class="mb-3 text-sm font-semibold">Pages</h2>

	{#if genError}
		<p class="mb-3 flex items-center gap-1.5 text-sm text-destructive">
			<ImageOff class="size-4" />
			Failed to generate thumbnails: {genError}
		</p>
	{/if}

	{#if coverError}
		<p class="mb-3 flex items-center gap-1.5 text-sm text-destructive">
			<ImageOff class="size-4" />
			{coverError}
		</p>
	{/if}

	<div class="grid grid-cols-2 gap-2 sm:grid-cols-3 md:grid-cols-4 lg:grid-cols-6 xl:grid-cols-8">
		{#each pages as index (index)}
			{#snippet pageActions()}
				<ContextMenu.Item
					disabled={favoritePending.has(`${itemId}:${index}`)}
					onSelect={() => toggleFavorite(index)}
				>
					<Heart
						class={favoritePages.has(index) ? 'size-4 fill-red-500 stroke-red-500' : 'size-4'}
					/>
					{favoritePages.has(index) ? 'Remove from favorites' : 'Favorite this page'}
				</ContextMenu.Item>
				{#if canSetCover}
					<ContextMenu.Item
						disabled={index === coverPage}
						aria-label={index === coverPage ? 'Current page is already the cover' : undefined}
						onSelect={() => setCover(index)}
					>
						<ImagePlus class="size-4" />
						Set as cover
					</ContextMenu.Item>
				{/if}
			{/snippet}
			<ImageContextMenu
				src={workKind.pageThumbnailSrc(itemId, index)}
				downloadName="{itemId}-page-{index + 1}.webp"
				actions={pageActions}
			>
				{#snippet trigger({ props })}
					<a
						{...props}
						href={resolve(`${pageHrefPrefix}/${itemId}/${index + 1}`)}
						tabindex="0"
						class="block aspect-[2/3] overflow-hidden rounded-md border border-border bg-muted transition-colors hover:border-primary"
					>
						{#if readyIndexes.has(index)}
							<img
								src={workKind.pageThumbnailSrc(itemId, index)}
								alt="Page {index + 1}"
								loading="lazy"
								class="size-full object-cover"
							/>
						{:else}
							<Skeleton class="size-full" />
						{/if}
					</a>
				{/snippet}
			</ImageContextMenu>
		{/each}
	</div>
</div>
