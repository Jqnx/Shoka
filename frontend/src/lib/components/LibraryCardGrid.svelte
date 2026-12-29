<script lang="ts">
	import ArchiveCard from '$lib/components/ArchiveCard.svelte';
	import { libraryView } from '$lib/libraryView.svelte';
	import type { Archive, Imageset } from '$lib/types';
	import type { PageWorkKind } from '$lib/workKind';

	let {
		items,
		kind = 'archive',
		selectionMode = false,
		lift = true,
		isSelected,
		onLongPress,
		onToggle
	}: {
		items: (Archive | Imageset)[];
		kind?: PageWorkKind;
		selectionMode?: boolean;
		lift?: boolean;
		isSelected?: (id: string) => boolean;
		onLongPress?: (id: string) => void;
		onToggle?: (id: string) => void;
	} = $props();
</script>

<div
	class={libraryView.view === 'grid'
		? 'grid grid-cols-3 gap-2 sm:grid-cols-4 md:grid-cols-5 lg:grid-cols-6 xl:grid-cols-7 2xl:grid-cols-8'
		: 'flex flex-col gap-1'}
>
	{#each items as item (item.id)}
		<ArchiveCard
			archive={item}
			{kind}
			layout={libraryView.view}
			{selectionMode}
			selected={isSelected?.(item.id) ?? false}
			{lift}
			{onLongPress}
			{onToggle}
		/>
	{/each}
</div>
