<script lang="ts">
	import './layout.css';
	import favicon from '$lib/assets/favicon.svg';
	import { Toaster } from '$lib/components/ui/sonner/index.js';
	import { theme } from '$lib/themes/theme.svelte';

	let { children, data } = $props();
	let appearance = $derived(theme.active?.appearance ?? data.theme.appearance);

	// Record the SSR-resolved theme so client-side switching has a baseline to
	// revert to. Deliberately does NOT touch the DOM - the injected `<style>`
	// block is already correct, so painting here would only risk a flash.
	$effect(() => {
		theme.hydrate(data.theme);
	});
</script>

<svelte:head>
	<link rel="icon" href={favicon} />
</svelte:head>

<Toaster theme={appearance} />
{@render children()}
