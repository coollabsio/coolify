{{-- Root view of the Svelte (Inertia) pages. The head, theme script, toasts and Echo come from
     layouts.base, so a Svelte page gets the same <html> state as a Livewire page. The global
     Livewire overlays stay here as islands, outside the Inertia app. --}}
{{-- Page title: every page controller passes a `title` prop with the text of the Livewire page's
     <x-slot:title>, e.g. Inertia::render('Storage/Index', ['title' => 'Storages | Coolify', ...]).
     layouts.base renders it with the instance display-name prefix in the first HTML, and app.ts
     sets document.title the same way on each Inertia visit. Pages do not set document.title. --}}
@php($title = $page['props']['title'] ?? null)
@extends('layouts.base')
@section('head')
    @vite('resources/js/inertia/app.ts')
    @livewireStyles
@endsection
@section('body')
    @parent
    @inertia
    {{-- Alpine (bundled with Livewire) runs <x-toast>. No Livewire component renders on Inertia pages. --}}
    @livewireScripts
@endsection
