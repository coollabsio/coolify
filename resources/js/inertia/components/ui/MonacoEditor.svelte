<script lang="ts" module>
    export type MonacoEditorProps = {
        /** The form field name; the editor element id is "monaco-editor-{suffix}". */
        id?: string | null;
        name?: string | null;
        value?: string | null;
        /** A Monaco language id ('yaml', 'dockerfile', 'nginx', 'shell', ...). */
        language?: string;
        readonly?: boolean;
        autofocus?: boolean;
        /** Blade `diff` + `original`: a side-by-side diff editor; the read-only left side shows this text, the right
         *  side is the (editable) value. */
        original?: string | null;
        /** Runs after each edit with the new value (wire:model.live). */
        onchange?: (value: string) => void;
    };

    /* eslint-disable @typescript-eslint/no-explicit-any */
    type Monaco = any;
    type AmdRequire = ((modules: string[], onLoad: () => void) => void) & { config(options: object): void };

    const MONACO_VERSION = '0.52.2';
    const base = `/js/monaco-editor-${MONACO_VERSION}/min`;
    let loading: Promise<Monaco> | null = null;

    /** Loads the AMD build of Monaco from public/js once, like the Blade component. */
    function loadMonaco(): Promise<Monaco> {
        loading ??= new Promise<Monaco>((resolve, reject) => {
            const w = window as any;
            const start = (): void => {
                const amdRequire = w.require as AmdRequire;
                amdRequire.config({ paths: { vs: `${base}/vs` } });
                const proxy = URL.createObjectURL(new Blob([
                    `self.MonacoEnvironment={baseUrl:'${window.location.origin}${base}'};importScripts('${window.location.origin}${base}/vs/base/worker/workerMain.js');`,
                ], { type: 'text/javascript' }));
                w.MonacoEnvironment = { getWorkerUrl: () => proxy };
                amdRequire(['vs/editor/editor.main'], () => {
                    const monaco = w.monaco;
                    if (!w.__coolifyMonacoThemeDefined) {
                        monaco.editor.defineTheme('coolify-dark', {
                            base: 'vs-dark',
                            inherit: true,
                            rules: [],
                            colors: {
                                'editor.background': '#0b0b0c',
                                'editorGutter.background': '#0b0b0c',
                                'editorStickyScroll.background': '#0b0b0c',
                                'minimap.background': '#0b0b0c',
                                'scrollbarSlider.background': '#ffffff1a',
                                'scrollbarSlider.hoverBackground': '#ffffff2e',
                                'scrollbarSlider.activeBackground': '#ffffff40',
                                'scrollbar.shadow': '#00000000',
                            },
                        });
                        w.__coolifyMonacoThemeDefined = true;
                    }
                    resolve(monaco);
                });
            };
            if (typeof w._amdLoaderGlobal !== 'undefined') {
                start();
                return;
            }
            const script = document.createElement('script');
            script.src = `${base}/vs/loader.js`;
            script.onload = start;
            script.onerror = () => {
                loading = null;
                reject(new Error('Could not load the editor.'));
            };
            document.head.appendChild(script);
        });

        return loading;
    }

    function registerNginx(monaco: Monaco): void {
        if (monaco.languages.getLanguages().some((registered: { id: string }) => registered.id === 'nginx')) {
            return;
        }
        monaco.languages.register({ id: 'nginx' });
        monaco.languages.setLanguageConfiguration('nginx', {
            comments: { lineComment: '#' },
            brackets: [['{', '}']],
            autoClosingPairs: [{ open: '{', close: '}' }],
        });
        monaco.languages.setMonarchTokensProvider('nginx', {
            defaultToken: '',
            tokenizer: {
                root: [
                    [/#.*$/, 'comment'],
                    [/\$[A-Za-z_]\w*/, 'variable'],
                    [/^\s*(server|location|upstream|http|events|types|map|if|include|listen|server_name|root|index|alias|return|rewrite|try_files|proxy_pass|proxy_set_header|proxy_http_version|fastcgi_pass|fastcgi_param|add_header|expires|error_page|access_log|error_log|gzip|gzip_types|charset|sendfile|keepalive_timeout|client_max_body_size|default_type|worker_processes|worker_connections|ssl_certificate|ssl_certificate_key|allow|deny|autoindex|set|break|internal|limit_req|limit_conn|resolver)\b/, 'keyword'],
                    [/^\s*[A-Za-z_][\w.]*/, 'type'],
                    [/"([^"\\]|\\.)*"/, 'string'],
                    [/'([^'\\]|\\.)*'/, 'string'],
                    [/\b\d+(\.\d+)?(ms|[smhdwMy]|[kKmMgG])?\b/, 'number'],
                    [/[{}();]/, 'delimiter'],
                    [/(~\*?|\^~|=|!=)/, 'operator'],
                ],
            },
        });
    }
</script>

<script lang="ts">
    // components/forms/monaco-editor.blade.php: Monaco loads only when an editor mounts.
    let {
        id = null,
        name = null,
        value = $bindable(''),
        language = '',
        readonly = false,
        autofocus = false,
        original = null,
        onchange,
    }: MonacoEditorProps = $props();
    let loadingEditor = $state(true);

    const uid = $props.id();
    let element = $state<HTMLDivElement>();
    let editor: any = null;
    let diffEditor: any = null;

    $effect(() => {
        const target = element;
        if (!target) {
            return;
        }
        let disposed = false;
        let observer: MutationObserver | null = null;
        let onBeforeInput: ((event: InputEvent) => void) | null = null;

        loadMonaco().then((monaco) => {
            if (disposed || !target.isConnected) {
                return;
            }
            if (language === 'nginx') {
                registerNginx(monaco);
            }
            const sharedOptions = {
                theme: document.documentElement.classList.contains('dark') ? 'coolify-dark' : 'vs',
                wordWrap: 'on',
                readOnly: readonly,
                minimap: { enabled: false },
                fontSize: '15px',
                lineNumbersMinChars: 3,
                automaticLayout: true,
                language,
                placeholder: 'Start typing here',
                domReadOnly: readonly,
                contextmenu: !readonly,
                renderLineHighlight: 'none',
                // Keep the full selection in Monaco's hidden textarea, so a native copy gets the full text.
                accessibilitySupport: 'on',
                accessibilityPageSize: 1073741824,
                stickyScroll: { enabled: false },
                padding: { top: 12, bottom: 12 },
                overviewRulerLanes: 0,
                overviewRulerBorder: false,
                hideCursorInOverviewRuler: true,
                scrollbar: { vertical: 'auto', horizontal: 'auto', verticalScrollbarSize: 8, horizontalScrollbarSize: 8, useShadows: false },
            };
            if (original !== null) {
                diffEditor = monaco.editor.createDiffEditor(target, {
                    ...sharedOptions,
                    originalEditable: false,
                    renderSideBySide: true,
                    renderOverviewRuler: false,
                    ignoreTrimWhitespace: false,
                });
                diffEditor.setModel({
                    original: monaco.editor.createModel(original, language),
                    modified: monaco.editor.createModel(value ?? '', language),
                });
                editor = diffEditor.getModifiedEditor();
            } else {
                editor = monaco.editor.create(target, { ...sharedOptions, value: value ?? '' });
            }
            loadingEditor = false;
            editor.onDidChangeModelContent(() => {
                const next = editor.getValue();
                if (next !== value) {
                    value = next;
                    onchange?.(next);
                }
            });
            observer = new MutationObserver(() => {
                monaco.editor.setTheme(document.documentElement.classList.contains('dark') ? 'coolify-dark' : 'vs');
            });
            observer.observe(document.documentElement, { attributes: true, attributeFilter: ['class'] });
            // Some clipboard tools insert pasted text as typed input; Monaco then indents each new line
            // again, so send multi-line input through paste.
            onBeforeInput = (event: InputEvent) => {
                const text = event.data ?? event.dataTransfer?.getData('text/plain') ?? '';
                if (event.isComposing || !event.inputType.startsWith('insert') || !text.includes('\n')) {
                    return;
                }
                event.preventDefault();
                editor.trigger('keyboard', 'paste', { text });
            };
            editor.getDomNode().addEventListener('beforeinput', onBeforeInput, true);
            if (autofocus) {
                setTimeout(() => editor?.focus(), 100);
            }
        });

        return () => {
            disposed = true;
            observer?.disconnect();
            if (diffEditor) {
                const model = diffEditor.getModel();
                diffEditor.dispose();
                model?.original?.dispose();
                model?.modified?.dispose();
                diffEditor = null;
            } else {
                editor?.dispose();
            }
            editor = null;
            target.replaceChildren();
        };
    });

    // A new value from outside (a reload or a reset) replaces the editor content.
    $effect(() => {
        const next = value ?? '';
        if (editor && editor.getValue() !== next) {
            editor.setValue(next);
        }
    });

    $effect(() => {
        editor?.updateOptions({ readOnly: readonly, domReadOnly: readonly, contextmenu: !readonly });
    });
</script>

<div class="coolify-monaco-editor flex-1">
    <div>
        <div id="monaco-editor-{uid}" data-name={name ?? id ?? undefined}></div>
        <div class="relative z-10 w-full h-full">
            {#if loadingEditor}
                <div class="absolute inset-0 z-50 flex items-center justify-center gap-2 bg-white/70 text-[13px] text-neutral-500 backdrop-blur-[1px] dark:bg-[#0b0b0c]/70 dark:text-fg-dim">
                    <span class="size-4 animate-spin rounded-full border-2 border-neutral-300 border-t-transparent dark:border-white/25 dark:border-t-transparent"></span>
                    Loading editor
                </div>
            {/if}
            <div bind:this={element} class={['w-full text-md', readonly && 'opacity-65']}
                style="height: var(--editor-height, calc(100vh - 20rem)); min-height: 150px;"></div>
        </div>
    </div>
</div>
