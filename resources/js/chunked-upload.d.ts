export function uploadInChunks(
    url: string,
    file: File,
    options?: { fields?: Record<string, string>; onProgress?: (percent: number) => void; signal?: AbortSignal },
): Promise<{ uploadId: string; response: unknown }>;
