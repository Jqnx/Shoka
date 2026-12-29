<script lang="ts">
	import * as Dialog from '$lib/components/ui/dialog/index.js';
	import ReadingListDialogBody from './ReadingListDialogBody.svelte';
	import type { PageWorkKind } from '$lib/workKind';

	let {
		open = $bindable(false),
		kind = 'archive',
		itemId,
		itemIds,
		onAdded,
		returnFocusTo
	}: {
		open?: boolean;
		kind?: PageWorkKind;
		itemId?: string;
		itemIds?: string[];
		onAdded?: () => void;
		returnFocusTo?: () => HTMLElement | null;
	} = $props();
</script>

<Dialog.Root bind:open>
	{#if open}
		{#key itemId ?? 'bulk'}
			<ReadingListDialogBody
				{kind}
				{itemId}
				{itemIds}
				{returnFocusTo}
				onClose={() => (open = false)}
				onAdded={() => {
					open = false;
					onAdded?.();
				}}
			/>
		{/key}
	{/if}
</Dialog.Root>
