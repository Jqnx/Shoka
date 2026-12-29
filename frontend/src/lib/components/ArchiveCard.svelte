<script lang="ts">
	import { resolve } from '$app/paths';
	import { page } from '$app/state';
	import ArchiveCover from '$lib/components/ArchiveCover.svelte';
	import { Badge } from '$lib/components/ui/badge';
	import { progressPercent } from '$lib/progress';
	import { Check } from '@lucide/svelte';
	import type { Archive, Imageset } from '$lib/types';
	import { workKinds, type PageWorkKind } from '$lib/workKind';

	let {
		archive,
		kind = 'archive',
		selectionMode = false,
		selected = false,
		lift = true,
		layout = 'grid',
		onLongPress,
		onToggle
	}: {
		kind?: PageWorkKind;
		archive: Archive | Imageset;
		/** When true, a plain click toggles selection instead of navigating. */
		selectionMode?: boolean;
		selected?: boolean;
		/** Leave hover lift/shadow to the parent wrapper so sibling overlays move with the card. */
		lift?: boolean;
		/** Grid covers or a compact horizontal row for library list view. */
		layout?: 'grid' | 'list';
		/** Fired after a sustained press; the parent enters selection mode. */
		onLongPress?: (id: string) => void;
		onToggle?: (id: string) => void;
	} = $props();

	// Carries the current list page (sort/filters/pagination and all) through
	// to the archive detail page, so its "back" link can return here exactly
	// as left, instead of a bare library link.
	const from = $derived.by(() => {
		const url = new URL(page.url.href);
		const stateTab = page.state?.tab;

		if (stateTab && stateTab !== 'archives') url.searchParams.set('tab', stateTab);
		else if (stateTab === 'archives') url.searchParams.delete('tab');

		return url.pathname + url.search;
	});
	const href = $derived(
		resolve(`${workKinds[kind].detailPath}/${archive.id}?from=${encodeURIComponent(from)}`)
	);
	const progressLabel = $derived.by(() => {
		if (!archive.progress) return '—';
		if (archive.progress.completed) return 'Completed';
		return `${progressPercent(archive.progress, archive.page_count)}%`;
	});

	const LONG_PRESS_MS = 800;
	// A press that drifts further than this is a scroll/drag, not a hold -
	// without it, swiping the grid on a touch screen would select cards.
	const MOVE_TOLERANCE_PX = 10;

	let pressTimer: ReturnType<typeof setTimeout> | undefined;
	let startX = 0;
	let startY = 0;
	// Which pointer type started the current interaction - so the context
	// menu is only suppressed for a touch/pen long-press, never a real
	// desktop right-click (which must keep "open in new tab" etc.).
	let lastPointerType = 'mouse';
	// Set when the timer fires so the click that follows the release can be
	// swallowed - otherwise releasing a long press would immediately toggle
	// off the selection it just created (or navigate).
	let longPressFired = false;

	function cancelPress() {
		clearTimeout(pressTimer);
		pressTimer = undefined;
	}

	function handlePointerDown(e: PointerEvent) {
		lastPointerType = e.pointerType;
		// Ignore secondary/middle buttons so right-click and open-in-new-tab
		// keep behaving normally.
		if (e.pointerType === 'mouse' && e.button !== 0) return;
		longPressFired = false;
		startX = e.clientX;
		startY = e.clientY;
		cancelPress();
		pressTimer = setTimeout(() => {
			longPressFired = true;
			onLongPress?.(archive.id);
		}, LONG_PRESS_MS);
	}

	function handlePointerMove(e: PointerEvent) {
		if (!pressTimer) return;
		if (
			Math.abs(e.clientX - startX) > MOVE_TOLERANCE_PX ||
			Math.abs(e.clientY - startY) > MOVE_TOLERANCE_PX
		) {
			cancelPress();
		}
	}

	function handleClick(e: MouseEvent) {
		if (longPressFired) {
			// The hold already selected this card; consume its click.
			e.preventDefault();
			longPressFired = false;
			return;
		}
		if (selectionMode) {
			e.preventDefault();
			onToggle?.(archive.id);
		}
	}

	// Only swallow the context menu when it follows a touch/pen long-press
	// (where it would otherwise interrupt the hold-to-select gesture). A
	// mouse right-click keeps its native menu.
	function handleContextMenu(e: MouseEvent) {
		if (lastPointerType !== 'mouse') e.preventDefault();
	}

	// Keyboard parity: in selection mode the anchor shouldn't navigate, and
	// Space is the conventional toggle key once it acts like a checkbox.
	function handleKeyDown(e: KeyboardEvent) {
		if (!selectionMode) return;
		if (e.key === ' ' || e.key === 'Enter') {
			e.preventDefault();
			onToggle?.(archive.id);
		}
	}
</script>

<a
	href={selectionMode ? undefined : href}
	data-sveltekit-preload-data="tap"
	draggable="false"
	role={selectionMode ? 'checkbox' : undefined}
	aria-checked={selectionMode ? selected : undefined}
	tabindex={selectionMode ? 0 : undefined}
	onpointerdown={handlePointerDown}
	onpointermove={handlePointerMove}
	onpointerup={cancelPress}
	onpointercancel={cancelPress}
	onpointerleave={cancelPress}
	onclick={handleClick}
	onkeydown={handleKeyDown}
	oncontextmenu={handleContextMenu}
	class="group relative {layout === 'list'
		? 'grid cursor-pointer touch-pan-y grid-cols-[32px_minmax(0,1fr)_56px] items-center gap-x-3 overflow-hidden rounded-md border bg-card px-2 py-1.5 select-none hover:bg-muted/40 md:grid-cols-[32px_minmax(0,1.6fr)_minmax(0,1.1fr)_56px_88px] lg:grid-cols-[32px_minmax(0,1.6fr)_minmax(0,1.1fr)_minmax(0,1.1fr)_56px_88px_56px] xl:grid-cols-[32px_minmax(0,1.8fr)_minmax(0,1.2fr)_minmax(0,1fr)_minmax(0,1fr)_56px_72px_56px]'
		: 'flex h-full cursor-pointer touch-pan-y flex-col overflow-hidden rounded-lg border bg-card select-none'} {layout ===
		'grid' && lift
		? 'transition-all hover:-translate-y-0.5 hover:shadow-md'
		: ''} {selected ? 'border-primary ring-2 ring-primary' : 'border-border'}"
>
	<!-- Cover -->
	<div
		class="relative aspect-[2/3] {layout === 'list'
			? 'w-8 shrink-0 rounded'
			: 'w-full'} overflow-hidden bg-muted"
	>
		<ArchiveCover
			{archive}
			{kind}
			mouseOnly={onLongPress !== undefined}
			class="absolute inset-0 size-full object-cover"
		/>
		{#if layout === 'grid'}
			<div
				class="pointer-events-none absolute inset-x-0 bottom-0 h-2/3 bg-gradient-to-t from-black/80 via-black/30 to-transparent opacity-0 transition-opacity group-hover:opacity-100"
			></div>

			{#if archive.progress}
				<div class="pointer-events-none absolute inset-x-0 top-0 h-1.5">
					<div
						class="h-full bg-sidebar-primary transition-all"
						style="width: {progressPercent(archive.progress, archive.page_count)}%"
					></div>
				</div>
			{/if}

			<div class="pointer-events-none absolute top-1.5 right-1.5">
				<span class="rounded bg-black/60 px-1.5 py-0.5 text-[11px] font-medium text-white/90">
					{archive.page_count}p
				</span>
			</div>
		{/if}

		{#if selectionMode}
			<div class="absolute inset-0 bg-primary/10"></div>
			<div class="absolute top-1.5 left-1.5">
				<div
					class="flex size-5 items-center justify-center rounded-full border-2 {selected
						? 'border-primary bg-primary text-primary-foreground'
						: 'border-white/80 bg-black/40'}"
				>
					{#if selected}
						<Check class="size-3" />
					{/if}
				</div>
			</div>
		{/if}
	</div>

	{#if layout === 'grid'}
		<!-- Card body -->
		<div class="flex flex-col gap-1 p-2">
			<p
				class="line-clamp-2 text-xs leading-tight font-medium text-card-foreground group-hover:text-foreground"
			>
				{archive.title}
			</p>
			{#if archive.artists?.length}
				<p class="truncate text-xs text-muted-foreground">{archive.artists.join(', ')}</p>
			{/if}
			<div class="mt-0.5 flex flex-wrap gap-1">
				{#if archive.category}
					<Badge variant="secondary" class="h-4 px-1.5 text-[11px]">{archive.category}</Badge>
				{/if}
				{#if archive.language}
					<Badge variant="outline" class="h-4 px-1.5 text-[11px]">{archive.language}</Badge>
				{/if}
			</div>
		</div>
	{:else}
		<div class="flex min-w-0 items-center gap-2">
			<span
				class="min-w-0 flex-1 truncate text-xs font-medium text-card-foreground group-hover:text-foreground"
				title={archive.title}
			>
				{archive.title}
			</span>
			{#if archive.progress}
				<span
					class="shrink-0 text-[10px] leading-none text-muted-foreground tabular-nums md:hidden"
					title="Reading progress"
				>
					{progressLabel}
				</span>
			{/if}
		</div>
		<span
			class="hidden min-w-0 truncate text-xs text-muted-foreground md:block"
			title={archive.artists?.join(', ')}
		>
			{archive.artists?.length ? archive.artists.join(', ') : '—'}
		</span>
		<span
			class="hidden min-w-0 truncate text-xs text-muted-foreground lg:block"
			title={archive.category ?? undefined}
		>
			{archive.category || '—'}
		</span>
		<span
			class="hidden min-w-0 truncate text-xs text-muted-foreground xl:block"
			title={archive.language ?? undefined}
		>
			{archive.language || '—'}
		</span>
		<span class="text-right text-xs text-muted-foreground tabular-nums">
			{archive.page_count}p
		</span>
		<span class="hidden min-w-0 truncate text-xs text-muted-foreground md:block">
			{progressLabel}
		</span>
		<span
			class="hidden text-right text-xs text-muted-foreground tabular-nums lg:block"
			title={archive.rating ? `${archive.rating} out of 5 stars` : undefined}
		>
			{archive.rating ? `★ ${archive.rating}` : '—'}
		</span>
	{/if}
</a>
