<script lang="ts">
	import { onMount } from 'svelte';
	import ArchiveLibraryPage from './ArchiveLibraryPage.svelte';
	import AudioLibraryPage from './AudioLibraryPage.svelte';
	import { libraryView } from '$lib/libraryView.svelte';

	let { data, form } = $props();

	onMount(() => libraryView.init());
</script>

{#if data.kind === 'audio'}
	<AudioLibraryPage {data} {form} />
{:else}
	<ArchiveLibraryPage {data} {form} />
{/if}
