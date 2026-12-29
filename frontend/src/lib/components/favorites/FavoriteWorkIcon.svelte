<script lang="ts">
	import { AudioLines, BookOpen, Images } from '@lucide/svelte';

	let { kind, class: className = '' }: { kind: string; class?: string } = $props();
</script>

{#if kind === 'audio'}
	<AudioLines class={className} />
{:else if kind === 'imageset'}
	<Images class={className} />
{:else}
	<BookOpen class={className} />
{/if}
