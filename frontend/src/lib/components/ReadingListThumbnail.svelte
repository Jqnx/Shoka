<script lang="ts">
	import { onDestroy, untrack } from 'svelte';
	import { SvelteSet } from 'svelte/reactivity';
	import { List } from '@lucide/svelte';
	import { coverPollCount, watchCover } from '$lib/components/coverWatch.svelte';
	import { coverSrc, type ReadingListArchivePreview } from '$lib/types';

	let { previews }: { previews: ReadingListArchivePreview[] } = $props();

	let failed = new SvelteSet<string>();
	let items = $derived(previews.slice(0, 4));
	const watching = new Map<string, () => void>();

	let initialized = false;
	let previewsRef: ReadingListArchivePreview[] | undefined;
	let pollRef = -1;
	$effect(() => {
		const currentPreviews = previews;
		const currentPoll = coverPollCount();
		if (!initialized) {
			initialized = true;
			previewsRef = currentPreviews;
			pollRef = currentPoll;
			return;
		}
		if (currentPreviews === previewsRef && currentPoll === pollRef) return;
		previewsRef = currentPreviews;
		pollRef = currentPoll;
		untrack(() => failed.clear());
	});

	// Covers can still be generating when a list is first rendered. Watch any
	// failed preview until it loads or the shared poller gives up, and keep the
	// watcher registered across retries so the poll budget is not reset.
	$effect(() => {
		const sources = new Map(items.map((preview) => [coverSrc(preview), preview.id]));
		for (const [src, stop] of watching) {
			if (!sources.has(src)) {
				stop();
				watching.delete(src);
			}
		}
		for (const [src, id] of sources) {
			if (failed.has(src) && !watching.has(src)) {
				watching.set(src, watchCover(id));
			}
		}
	});

	function stopWatching(src: string) {
		const stop = watching.get(src);
		if (!stop) return;
		stop();
		watching.delete(src);
	}

	// A server-rendered image can finish failing before hydration attaches
	// onerror. Settle that pre-hydration state when the image is mounted.
	function settleImage(node: HTMLImageElement, src: string) {
		if (node.complete && node.naturalWidth === 0) failed.add(src);
	}

	onDestroy(() => {
		for (const stop of watching.values()) stop();
		watching.clear();
	});
</script>

{#snippet thumb(preview: ReadingListArchivePreview)}
	{@const src = coverSrc(preview)}
	{#if failed.has(src)}
		<div class="size-full bg-muted"></div>
	{:else}
		<img
			{src}
			alt=""
			loading="lazy"
			draggable="false"
			class="size-full object-cover"
			{@attach (node) => settleImage(node, src)}
			onload={() => {
				failed.delete(src);
				stopWatching(src);
			}}
			onerror={() => failed.add(src)}
		/>
	{/if}
{/snippet}

{#if items.length === 0}
	<div class="flex size-full items-center justify-center bg-muted">
		<List class="size-10 text-muted-foreground/40" aria-hidden="true" />
	</div>
{:else if items.length === 1}
	<div class="size-full overflow-hidden bg-muted">
		{@render thumb(items[0])}
	</div>
{:else if items.length === 2}
	<div class="grid size-full grid-cols-2 gap-0.5 bg-background">
		<div class="overflow-hidden bg-muted">{@render thumb(items[0])}</div>
		<div class="overflow-hidden bg-muted">{@render thumb(items[1])}</div>
	</div>
{:else if items.length === 3}
	<div class="grid size-full grid-cols-2 grid-rows-2 gap-0.5 bg-background">
		<div class="row-span-2 overflow-hidden bg-muted">{@render thumb(items[0])}</div>
		<div class="overflow-hidden bg-muted">{@render thumb(items[1])}</div>
		<div class="overflow-hidden bg-muted">{@render thumb(items[2])}</div>
	</div>
{:else}
	<div class="grid size-full grid-cols-2 grid-rows-2 gap-0.5 bg-background">
		{#each items as preview (preview.id)}
			<div class="overflow-hidden bg-muted">{@render thumb(preview)}</div>
		{/each}
	</div>
{/if}
