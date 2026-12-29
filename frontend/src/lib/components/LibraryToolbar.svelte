<script lang="ts">
	import * as Select from '$lib/components/ui/select';
	import { Button } from '$lib/components/ui/button';
	import { libraryView } from '$lib/libraryView.svelte';
	import { LayoutGrid, List, Shuffle } from '@lucide/svelte';
	import type { SortOptionResponse } from '$lib/types';

	let {
		total,
		shuffleHref,
		sortOptions,
		sortValue,
		sortLabel,
		onSortChange
	}: {
		total: number;
		shuffleHref: string;
		sortOptions: SortOptionResponse[];
		sortValue: string;
		sortLabel: string;
		onSortChange: (value: string) => void;
	} = $props();
</script>

{#if total > 0}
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

<Select.Root type="single" value={sortValue} onValueChange={onSortChange}>
	<Select.Trigger class="h-8 w-[190px]">
		{sortLabel}
	</Select.Trigger>
	<Select.Content>
		<Select.Group>
			<Select.Label>Sort</Select.Label>
			{#each sortOptions as opt (opt.value)}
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
