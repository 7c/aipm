import { useCallback, useEffect, useRef, useState, type ClipboardEvent, type DragEvent } from "react";
import { api, errorMessage, unwrap, type Schemas } from "../api/client";

export type Picture = Schemas["Picture"];

/**
 * Pictures that go with what the human writes: a screenshot pasted into an answer, a request for a
 * revision, a reply on a todo or a note. Each is kept on the server as soon as it is pasted, and
 * its id goes along when the words are sent.
 */
export interface PastedPicture {
  key: string;
  name: string;
  /** To show it before it is sent; empty where a browser cannot. */
  preview: string;
  state: "sending" | "kept" | "failed";
  picture?: Picture;
  error?: string;
}

/** What the server takes, and how many go with one message. */
export const PICTURE_TYPES = ["image/png", "image/jpeg", "image/webp", "image/gif"];
export const MOST_PICTURES = 8;

/** The pictures among what was pasted or dropped. */
export function picturesIn(data: DataTransfer | null | undefined): File[] {
  if (!data) return [];
  const files = [...(data.files ?? [])];
  // A screenshot from the clipboard is an item, and in some browsers no file.
  if (files.length === 0) {
    for (const item of data.items ?? []) {
      const file = item.kind === "file" ? item.getAsFile() : null;
      if (file) files.push(file);
    }
  }
  return files.filter((f) => f.type.startsWith("image/"));
}

/** The bytes of a file, also where a browser's files cannot say them by themselves. */
function bytesOf(file: Blob): Promise<ArrayBuffer> {
  if (typeof file.arrayBuffer === "function") return file.arrayBuffer();
  return new Promise((resolve, reject) => {
    const reader = new FileReader();
    reader.onload = () => resolve(reader.result as ArrayBuffer);
    reader.onerror = () => reject(reader.error ?? new Error("the picture could not be read"));
    reader.readAsArrayBuffer(file);
  });
}

async function keep(handle: string, file: File): Promise<Picture> {
  // The picture itself is the body, as its bytes: every browser sends those alike.
  const bytes = new Uint8Array(await bytesOf(file));
  return unwrap(
    api.POST("/api/v1/projects/{project}/pictures", {
      params: { path: { project: handle } },
      body: bytes as unknown as string,
      bodySerializer: (body: unknown) => body as BodyInit,
      headers: { "Content-Type": "application/octet-stream" },
    }),
  );
}

let made = 0;

/** The pictures of one field: pasted, dropped or chosen, kept on the server, and taken out again. */
export function usePictures(handle: string) {
  const [items, setItems] = useState<PastedPicture[]>([]);
  const live = useRef(true);
  useEffect(
    () => () => {
      live.current = false;
    },
    [],
  );

  const add = useCallback(
    (files: File[]) => {
      for (const file of files) {
        const key = `p${++made}`;
        const known = PICTURE_TYPES.includes(file.type);
        const preview = known && typeof URL.createObjectURL === "function" ? URL.createObjectURL(file) : "";
        const name = file.name || "picture";
        setItems((before) => {
          if (before.filter((p) => p.state !== "failed").length >= MOST_PICTURES) {
            return [...before, { key, name, preview: "", state: "failed", error: `At most ${MOST_PICTURES} pictures go with one message.` }];
          }
          if (!known) return [...before, { key, name, preview: "", state: "failed", error: "Only PNG, JPEG, WebP or GIF pictures are taken." }];
          void keep(handle, file).then(
            (picture) => live.current && setItems((now) => now.map((p) => (p.key === key ? { ...p, state: "kept", picture } : p))),
            (err: unknown) => live.current && setItems((now) => now.map((p) => (p.key === key ? { ...p, state: "failed", error: errorMessage(err) } : p))),
          );
          return [...before, { key, name, preview, state: "sending" }];
        });
      }
    },
    [handle],
  );

  const remove = useCallback((key: string) => {
    setItems((before) => {
      const gone = before.find((p) => p.key === key);
      if (gone?.preview && typeof URL.revokeObjectURL === "function") URL.revokeObjectURL(gone.preview);
      return before.filter((p) => p.key !== key);
    });
  }, []);

  const clear = useCallback(() => {
    setItems((before) => {
      for (const p of before) if (p.preview && typeof URL.revokeObjectURL === "function") URL.revokeObjectURL(p.preview);
      return [];
    });
  }, []);

  /** For the field or the form around it: a picture in what is pasted is kept, and words are pasted as ever. */
  const onPaste = useCallback(
    (e: ClipboardEvent) => {
      const files = picturesIn(e.clipboardData);
      if (files.length === 0) return;
      e.preventDefault();
      add(files);
    },
    [add],
  );

  const onDrop = useCallback(
    (e: DragEvent) => {
      const files = picturesIn(e.dataTransfer);
      if (files.length === 0) return;
      e.preventDefault();
      add(files);
    },
    [add],
  );

  const ids = items.filter((p) => p.state === "kept" && p.picture).map((p) => p.picture!.id);
  return { items, add, remove, clear, onPaste, onDrop, ids, busy: items.some((p) => p.state === "sending") };
}

export type Pictures = ReturnType<typeof usePictures>;

/** What is sent in place of words when a picture says it all: the server wants words with it. */
export function wordsFor(pictures: number): string {
  return pictures === 1 ? "See the picture." : "See the pictures.";
}

/** "34 kB", "1.2 MB" */
export function sizeWords(bytes: number): string {
  if (bytes >= 1 << 20) return `${(bytes / (1 << 20)).toFixed(1)} MB`;
  if (bytes >= 1 << 10) return `${bytes >> 10} kB`;
  return `${bytes} bytes`;
}
