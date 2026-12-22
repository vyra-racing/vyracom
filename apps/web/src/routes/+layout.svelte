<script lang="ts">
	import '../app.css';

	let { children } = $props();
	let light = $state(localStorage.getItem('theme') === 'light');

	$effect(() => {
		document.documentElement.dataset.theme = light ? 'light' : 'dark';
		localStorage.setItem('theme', light ? 'light' : 'dark');
	});
</script>

<main>
	{@render children()}
	<label class="check dim"><input type="checkbox" bind:checked={light} /> Light, high-visibility theme</label>
</main>
