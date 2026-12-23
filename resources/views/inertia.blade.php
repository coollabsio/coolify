{{-- Root view of the Svelte (Inertia) pages. The head, theme script and Echo come from layouts.base, so a
     Svelte page gets the same <html> state as a Livewire page. $inertia makes layouts.base skip Livewire, Alpine,
     and app.js: the Inertia bundle (resources/js/inertia/app.ts) renders the toasts and the icon tooltip. --}}
{{-- Page title: every page controller passes a `title` prop with the text of the Livewire page's
     <x-slot:title>, e.g. Inertia::render('Storage/Index', ['title' => 'Storages | Coolify', ...]).
     layouts.base renders it with the instance display-name prefix in the first HTML, and app.ts
     sets document.title the same way on each Inertia visit. Pages do not set document.title. --}}
@php($title = $page['props']['title'] ?? null)
@php($inertia = true)
@extends('layouts.base')
@section('head')
    @vite('resources/js/inertia/app.ts')
@endsection
@section('body')
    @parent
    @inertia
@endsection
