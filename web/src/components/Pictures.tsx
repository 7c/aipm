import { cx } from "../lib/cx";
import { PICTURE_TYPES, sizeWords, type Picture, type Pictures } from "../lib/pictures";
import { buttonClass } from "./ui";

/**
 * Under a field: the pictures that go with the words, each to be taken out again, and a button for
 * where pasting is no way, such as on a phone.
 */
export function PictureTray({ pictures, hint, className }: { pictures: Pictures; hint?: boolean; className?: string }) {
  return (
    <div className={cx("space-y-2", className)} data-testid="picture-tray">
      {pictures.items.length > 0 && (
        <ul className="flex flex-wrap gap-2" aria-label="Pictures that go with it">
          {pictures.items.map((p) => (
            <li
              key={p.key}
              data-testid="pasted-picture"
              data-state={p.state}
              className={cx("flex max-w-full items-center gap-2 rounded-xl border bg-panel p-1 pl-1.5 text-xs", p.state === "failed" ? "border-bad text-bad" : "border-line text-muted")}
            >
              {p.preview ? (
                <img src={p.preview} alt="" className="size-10 shrink-0 rounded-lg object-cover" />
              ) : (
                <span aria-hidden className="grid size-10 shrink-0 place-items-center rounded-lg bg-neutral-fill text-muted">
                  <svg viewBox="0 0 20 20" className="size-5" fill="none" stroke="currentColor" strokeWidth="1.6" strokeLinecap="round" strokeLinejoin="round">
                    <rect x="3" y="4" width="14" height="12" rx="2" />
                    <path d="M3 13l4-4 3.5 3.5L13 10l4 4" />
                  </svg>
                </span>
              )}
              <span className="min-w-0 break-words">
                {p.state === "sending" && "Keeping it…"}
                {p.state === "kept" && p.picture && (
                  <>
                    <span className="text-fg">Picture</span>
                    {p.picture.width && p.picture.height ? ` ${p.picture.width}×${p.picture.height},` : ""} {sizeWords(p.picture.bytes)}
                  </>
                )}
                {p.state === "failed" && (p.error ?? "It could not be kept.")}
              </span>
              <button
                type="button"
                aria-label={p.state === "failed" ? "Take this away" : "Take this picture out"}
                title={p.state === "failed" ? "Take this away" : "Take this picture out"}
                data-testid="pasted-picture-remove"
                onClick={() => pictures.remove(p.key)}
                className="grid size-8 shrink-0 place-items-center rounded-lg text-muted hover:bg-neutral-fill hover:text-fg max-md:size-11"
              >
                <svg viewBox="0 0 12 12" className="size-3" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" aria-hidden>
                  <path d="M2.5 2.5l7 7M9.5 2.5l-7 7" />
                </svg>
              </button>
            </li>
          ))}
        </ul>
      )}
      <div className="flex flex-wrap items-center gap-x-2 gap-y-1 text-xs text-muted">
        <label className={buttonClass("ghost", true, "cursor-pointer max-md:min-h-11 max-md:px-3.5")} data-testid="picture-add">
          Add a picture
          <input
            type="file"
            accept={PICTURE_TYPES.join(",")}
            multiple
            className="sr-only"
            data-testid="picture-file"
            onChange={(e) => {
              pictures.add([...(e.target.files ?? [])]);
              e.target.value = ""; // the same file can be chosen again
            }}
          />
        </label>
        {hint && <span className="max-md:hidden">or paste a screenshot into the field</span>}
      </div>
    </div>
  );
}

/** Pictures that were sent with an answer, a reply or a note: small, and whole behind a click. */
export function SentPictures({ pictures, className }: { pictures?: Picture[] | null; className?: string }) {
  if (!pictures || pictures.length === 0) return null;
  return (
    <ul className={cx("flex flex-wrap gap-2", className)} data-testid="sent-pictures" aria-label={pictures.length === 1 ? "The picture that came with it" : "The pictures that came with it"}>
      {pictures.map((p, i) => (
        <li key={p.id}>
          <a
            href={`/api/v1/pictures/${p.id}`}
            target="_blank"
            rel="noreferrer"
            title="Open it whole"
            className="block rounded-lg border border-line bg-panel outline-offset-2 hover:border-ink"
          >
            <img
              src={`/api/v1/pictures/${p.id}`}
              alt={pictures.length === 1 ? "The picture that came with it" : `Picture ${i + 1} of ${pictures.length} that came with it`}
              width={p.width ?? undefined}
              height={p.height ?? undefined}
              loading="lazy"
              data-testid="sent-picture"
              className="h-auto max-h-28 w-auto max-w-40 rounded-lg object-contain"
            />
          </a>
        </li>
      ))}
    </ul>
  );
}
