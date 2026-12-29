<script lang="ts">
	import { onMount } from 'svelte';
	import ArchiveLibraryPage from './ArchiveLibraryPage.svelte';
	import ImagesetLibraryPage from './ImagesetLibraryPage.svelte';
	import AudioLibraryPage from './AudioLibraryPage.svelte';
	import { libraryView } from '$lib/libraryView.svelte';

	let { data, form } = $props();

	onMount(() => libraryView.init());
</script>

{#if data.kind === 'audio'}
	<AudioLibraryPage {data} {form} />
{:else if data.kind === 'imageset'}
	<ImagesetLibraryPage {data} />
{:else}
	<ArchiveLibraryPage {data} {form} />
{/if}
