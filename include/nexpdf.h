#ifndef NEXPDF_H
#define NEXPDF_H

#include <stddef.h>
#include <stdint.h>

#ifdef __cplusplus
extern "C" {
#endif

typedef struct NexPdfDocument NexPdfDocument;

typedef struct NexPdfBytes {
    uint8_t *ptr;
    size_t len;
} NexPdfBytes;

const char *nexpdf_version(void);

/* ---- Licensing -------------------------------------------------------------------------
 * Call nexpdf_license_activate once at start-up. Without a license the SDK is view-only and
 * rendered pages carry a watermark; trial keys unlock every module but keep the watermark.
 * Returns 2 (licensed), 1 (trial) or a negative code: -1 malformed, -2 bad signature,
 * -3 unsupported version, -4 expired, -5 not yet valid, -6 wrong platform, -7 wrong app id.
 * Calls that need a module the license lacks fail (0 / NULL) and set nexpdf_last_error. A call that
 * does the work of two modules needs both (nexpdf_template_fill_pdf: conversion + forms;
 * nexpdf_edit_text_block with replace_existing: editor + redaction; nexpdf_sync_apply_json:
 * annotations, + forms for form field records). The full function -> module table is at the top
 * of crates/nexpdf-ffi/src/lib.rs. */
int32_t nexpdf_license_activate(const char *key_or_xml, const char *platform, const char *app_id);
char *nexpdf_license_status_json(void);
char *nexpdf_last_error(void);
void nexpdf_clear_error(void);

/* ---- Threads ---------------------------------------------------------------------------
 * - Safe from any thread at any time: nexpdf_version, nexpdf_license_activate /
 *   nexpdf_license_status_json, nexpdf_last_error / nexpdf_clear_error, nexpdf_free_string /
 *   nexpdf_free_bytes (each buffer freed once), nexpdf_invoke, the functions that take no
 *   document (opening, converting bytes, signing bytes, ...) and the process-wide registries
 *   (nexpdf_register_*_font, nexpdf_ocr_load_model / nexpdf_ocr_unload_models,
 *   nexpdf_set_tsa_callback), which lock internally.
 * - One NexPdfDocument handle must not be used by two threads at the same time through the
 *   functions of this header (as in MuPDF, the caller serialises access to a document: one lock
 *   per document, or one thread per document). Different documents may be used in parallel,
 *   and a document may move between threads. nexpdf_free must not race with any other call on
 *   the same handle. Calls that take two documents (nexpdf_append_document, compare) read the
 *   second one: neither may be in use by another thread.
 * - nexpdf_invoke is the thread-safe form: each handle it returns holds its document behind a
 *   lock taken for the whole call (calls on one document run one at a time, two-document calls
 *   lock in handle order), and {"fn":"close"} removes the handle at once while the document is
 *   freed when the last call already using it returns.
 * - nexpdf_last_error is per thread: read it on the thread that made the failed call, before
 *   that thread makes another call (every call except nexpdf_last_error, nexpdf_clear_error,
 *   nexpdf_version and nexpdf_free* clears it first).
 * - The TSA callback (nexpdf_set_tsa_callback) may run on any thread that calls NexPDF, several
 *   times at once; see that function for replacing it.
 *
 * ---- JSON parameters --------------------------------------------------------------------
 * Every options / data JSON parameter is strict JSON (RFC 8259: no duplicate keys, no raw
 * control characters in strings, unpaired surrogate escapes, leading zeros or non-finite
 * numbers). Options objects accept only the keys documented for the function, each with its
 * type: an unknown key, a value of the wrong type or an unknown enum value fails the call, and
 * nexpdf_last_error names the key. null counts as a missing key. Byte strings inside JSON are
 * base64 (RFC 4648): standard or URL-safe alphabet (not mixed), padding optional but only at
 * the end, no whitespace, no non-zero bits after the last byte. */
/* The whole API behind one JSON call, for bridges that only pass strings (React Native, RPC):
 * {"fn":"to_xlsx","args":[handle]} -> {"ok":true,"result":...} | {"ok":false,"error":"..."}.
 * Documents are handle numbers, byte buffers base64; {"fn":"close","args":[h]} frees a handle.
 * Integer parameters take integral numbers within the C type's range. Safe from any thread
 * (see "Threads"). Never NULL; free with nexpdf_free_string. */
char *nexpdf_invoke(const char *request_json);
NexPdfDocument *nexpdf_open_bytes(const uint8_t *data, size_t len);
NexPdfDocument *nexpdf_from_html(const char *html);
/* A document opened from a signed PDF keeps its signatures valid: unchanged, the original bytes
 * come back; with changes they are appended as an incremental update. Changing the password of
 * a signed document, or nexpdf_save_linearized, rewrites the file and breaks its signatures. */
NexPdfBytes nexpdf_save_bytes(const NexPdfDocument *doc);
/* Linearized ("Fast Web View") PDF: the first page shows before the download ends. */
NexPdfBytes nexpdf_save_linearized(const NexPdfDocument *doc);
/* By file path (UTF-8; any path on Windows), for bridges that would otherwise carry whole
 * documents as base64 (React Native, nexpdf_invoke). nexpdf_open_file opens a PDF, or a JPEG /
 * PNG / TIFF picture as nexpdf_open_bytes does; password may be NULL ("password required" /
 * "incorrect password" in nexpdf_last_error). nexpdf_save_file saves as nexpdf_save_bytes
 * (signatures stay valid) through a temporary file in the same directory renamed over path, so
 * the file is never half-written and a document may be saved over the file it came from;
 * 1 on success, 0 on error. Not in the WebAssembly build (no file system). */
NexPdfDocument *nexpdf_open_file(const char *path, const char *password);
int32_t nexpdf_save_file(const NexPdfDocument *doc, const char *path);
void nexpdf_free(NexPdfDocument *doc);
/* An independent in-memory copy of doc: same objects, pending changes, password protection,
 * signed-file bytes (saves stay incremental) and settings (nexpdf_set_overprint). Free it with
 * nexpdf_free. NULL on error. */
NexPdfDocument *nexpdf_clone_document(const NexPdfDocument *doc);
/* Registers a Helvetica/Times/Courier-compatible font (e.g. Liberation) for non-embedded standard
 * fonts and PDF/A; needed by builds without bundled fonts. 1 on success, 0 if not such a font. */
int32_t nexpdf_register_standard_font(const uint8_t *data, size_t len);
/* 1 when the Liberation fonts are compiled in, 0 in the lighter builds. */
int32_t nexpdf_has_bundled_fonts(void);

int32_t nexpdf_page_count(const NexPdfDocument *doc);
char *nexpdf_extract_page_text(const NexPdfDocument *doc, size_t page_index);
char *nexpdf_extract_markdown(const NexPdfDocument *doc);

char *nexpdf_to_html(const NexPdfDocument *doc);
char *nexpdf_to_json(const NexPdfDocument *doc);
char *nexpdf_to_xml(const NexPdfDocument *doc);
char *nexpdf_to_csv(const NexPdfDocument *doc);
char *nexpdf_to_rtf(const NexPdfDocument *doc);
NexPdfBytes nexpdf_to_docx(const NexPdfDocument *doc);
/* Excel workbook (one sheet per page) and PowerPoint (one slide per page). */
NexPdfBytes nexpdf_to_xlsx(const NexPdfDocument *doc);
NexPdfBytes nexpdf_to_pptx(const NexPdfDocument *doc);
/* Word / Excel / PowerPoint bytes -> new PDF document (format detected). NULL on error. */
NexPdfDocument *nexpdf_open_office(const uint8_t *data, size_t len);
/* EPUB, FictionBook (.fb2, .fb2.zip), XPS/OpenXPS or CBZ comic archive as a new PDF (module: conversion). */
NexPdfDocument *nexpdf_open_ebook(const uint8_t *data, size_t len);
/* JPEG / PNG / TIFF bytes -> new PDF, one page per picture (nexpdf_open_bytes also accepts
 * pictures). NULL on error. */
NexPdfDocument *nexpdf_open_image(const uint8_t *data, size_t len);
/* Inserts the pictures of a JPEG / PNG / TIFF file as pages before `index` (clamped; page count
 * appends) (module: editor). Returns the number of pages added, -1 on error. */
int32_t nexpdf_insert_image_pages(NexPdfDocument *doc, size_t index, const uint8_t *data, size_t len);
/* OCR: recognise scanned pages and add a searchable text layer. options_json may be NULL:
 * {"engine":"auto|builtin|tesseract|neural","languages":"por+eng","dpi":300,"pages":[0],"force":false}
 * "languages" (codes joined by "+", "," or spaces): Tesseract codes, or the codes neural models
 * were loaded for (when empty or missing, these two use "por+eng+spa"). The built-in engine supports eng, por, spa, fra,
 * deu, ita, nld and cat (aliases en, pt, es, fr/fre, de/ger, it, nl/dut, ca; "" = all of them):
 * it reads only the letters of the listed languages (ß, é, ñ, ã, ...) and corrects doubtful
 * words with their lexicons. Codes it does not support are listed in "warnings"; when it
 * supports none of them the call fails (NULL, see nexpdf_last_error).
 * Returns a JSON report {"engine","pages","skipped","words","confidence","text":[...],
 * "languages":[...],"warnings":[...]} ("languages": those the built-in engine read) to free
 * with nexpdf_free_string, or NULL. */
char *nexpdf_ocr(NexPdfDocument *doc, const char *options_json);
/* Reflow: the text as responsive HTML for small screens. options_json may be NULL:
 * {"pages":[0],"images":true,"full_page":true,"title":"..."}. Free with nexpdf_free_string. */
char *nexpdf_to_reflow_html(const NexPdfDocument *doc, const char *options_json);
/* Page background (colour and/or RGB picture, rgb may be NULL). options_json:
 * {"color":"#fbf4e2","fit":"cover|stretch|center","scale":1,"opacity":1,"pages":[]}.
 * Returns pages changed or -1. */
int32_t nexpdf_set_page_background(NexPdfDocument *doc, const char *options_json, const uint8_t *rgb, size_t len, uint32_t width, uint32_t height);
int32_t nexpdf_remove_page_background(NexPdfDocument *doc, const char *pages_json);
/* Picture stamp annotation from RGBA pixels (transparency kept). 1 on success. */
int32_t nexpdf_add_image_stamp(NexPdfDocument *doc, size_t page, double llx, double lly, double urx, double ury, const uint8_t *rgba, size_t len, uint32_t width, uint32_t height, double opacity);
/* Stored measurements: json {"kind":"distance|perimeter|area","points":[[x,y],...],"unit":"mm",
 * "per_point":0.3528,"label":"1:100","color":"#2f54d6"}. Returns {"num","gen","value","text"}. */
char *nexpdf_add_measurement(NexPdfDocument *doc, size_t page, const char *json);
char *nexpdf_measurements_json(const NexPdfDocument *doc);

int32_t nexpdf_add_watermark(NexPdfDocument *doc, const char *text);
/* AES-256. user_pw "" or NULL with an owner password: opens without a password, content
 * encrypted, permissions (print and fill forms) enforced. Empty owner_pw = user_pw; both empty fails. */
int32_t nexpdf_encrypt_aes256(NexPdfDocument *doc, const char *user_pw, const char *owner_pw);
int32_t nexpdf_convert_pdfa(NexPdfDocument *doc);
int32_t nexpdf_convert_pdfx(NexPdfDocument *doc);
int32_t nexpdf_reverse_pages(NexPdfDocument *doc);
/* Adds degrees (a multiple of 90, negative turns left; others fail) to the page's rotation,
 * inherited /Rotate included. */
int32_t nexpdf_rotate_page(NexPdfDocument *doc, size_t page_index, int32_t degrees);
int32_t nexpdf_delete_page(NexPdfDocument *doc, size_t page_index);
int32_t nexpdf_add_blank_page(NexPdfDocument *doc);

/* Overprint simulation for later renders: 0 = PDF/X documents only (default), 1 = always, 2 = never. */
int32_t nexpdf_set_overprint(NexPdfDocument *doc, int32_t mode);
NexPdfBytes nexpdf_render_page_png(const NexPdfDocument *doc, size_t page_index, double dpi);
NexPdfBytes nexpdf_render_thumb_png(const NexPdfDocument *doc, size_t page_index, uint32_t max_dim);
double nexpdf_page_width(const NexPdfDocument *doc, size_t page_index);
double nexpdf_page_height(const NexPdfDocument *doc, size_t page_index);
/* Page width/height are the displayed size: crop box, rotation and /UserUnit applied. On error
 * (NULL handle, page out of range) they return 595 / 842 (A4) and set nexpdf_last_error.
 * nexpdf_page_view_json adds the rotation, the crop box and the PDF -> display matrix. */
char *nexpdf_page_view_json(const NexPdfDocument *doc, size_t page_index);

int32_t nexpdf_add_annotation(NexPdfDocument *doc, size_t page_index, const char *kind,
                              const char *color_hex, double opacity, const char *contents,
                              double llx, double lly, double urx, double ury);
int32_t nexpdf_add_ink(NexPdfDocument *doc, size_t page_index, const char *color_hex,
                       double stroke_width, double opacity, const char *coords);
int32_t nexpdf_add_line(NexPdfDocument *doc, size_t page_index, const char *kind, const char *color_hex,
                        double opacity, double stroke_width, double x1, double y1, double x2, double y2);
/* Annotations of a page (form widgets, links and popups excluded): [{"num","gen","kind","color",
 * "contents","llx","lly","urx","ury","author","subject","created","modified" (ISO 8601 or null),
 * "opacity","border_width","flags":["print","readonly",...],"flags_value"}]. File attachments
 * ("kind":"FileAttachment") add "file_name". */
char *nexpdf_annotations_json(const NexPdfDocument *doc, size_t page_index);
/* nexpdf_annotations_json, nexpdf_search_json, nexpdf_page_blocks_json and the other per-page JSON
 * readers return NULL with nexpdf_last_error set for a NULL handle or an out-of-range page
 * ("[]" only means "nothing found"). */
int32_t nexpdf_remove_annotation(NexPdfDocument *doc, size_t page_index, uint32_t num, uint16_t generation);
int32_t nexpdf_move_annotation(NexPdfDocument *doc, uint32_t num, uint16_t generation, double dx, double dy);
/* Matches of query on every page: [{"page","context","llx","lly","urx","ury","rects":[[llx,lly,
 * urx,ury],...]}]. llx..ury box the whole match; "rects" has one box per line it covers, top line
 * first (highlight these for a match that wraps). */
char *nexpdf_search_json(const NexPdfDocument *doc, const char *query);
char *nexpdf_page_blocks_json(const NexPdfDocument *doc, size_t page_index);
/* Module: editor; with replace_existing (the old text is removed for good) also redaction. */
int32_t nexpdf_edit_text_block(NexPdfDocument *doc, size_t page_index, const char *text,
                               const char *color_hex, double font_size, int32_t bold, int32_t italic,
                               int32_t replace_existing, double llx, double lly, double urx, double ury);
/* kind: text, checkbox, radio, combobox, listbox, button, signature or barcode. Check boxes and
 * radio buttons start unchecked (/AS /Off; /Yes is the ticked state). 1 on success, 0 on error
 * (unknown kind, duplicate name, bad page). */
int32_t nexpdf_add_form_field(NexPdfDocument *doc, size_t page_index, const char *kind,
                              const char *name, double llx, double lly, double urx, double ury);
int32_t nexpdf_apply_redaction(NexPdfDocument *doc, size_t page_index,
                               double llx, double lly, double urx, double ury, int32_t fill_white);
/* Finds and permanently redacts every match. mode: 0 = text, 1 = regular expression,
 * 2 = pattern id (email, phone, credit-card, iban, pt-nif, us-ssn, ipv4, url, date).
 * Returns the number of areas redacted, or -1 on error. */
int32_t nexpdf_redact_matches(NexPdfDocument *doc, const char *query, int32_t mode, int32_t fill_white);
/* Tags the document for accessibility (PDF/UA structure tree, language, title, metadata).
 * lang: BCP 47 tag or NULL for en-US; force: re-tag an already tagged document.
 * Returns a JSON report (free with nexpdf_free_string) or NULL on error. */
char *nexpdf_auto_tag(NexPdfDocument *doc, const char *lang, int32_t force);
/* Document assistant retrieval: the k passages most relevant to question (offline BM25) and a
 * page-tagged context of at most max_chars characters (0 = 200000) to send to a language model.
 * Returns {"passages":[{"page","text","score"}],"context":"...","context_pages":[...]} (free with
 * nexpdf_free_string) or NULL on error. */
char *nexpdf_ask_document(const NexPdfDocument *doc, const char *question, uint32_t k, uint32_t max_chars);
int32_t nexpdf_duplicate_page(NexPdfDocument *doc, size_t page_index);

/* ---- Extended API ----------------------------------------------------------------------
 * int32_t actions return 1/0; counts return >= 0 or -1. Strings are freed with
 * nexpdf_free_string, buffers with nexpdf_free_bytes, documents with nexpdf_free.
 * Every failure sets nexpdf_last_error(). */

/* Annotations (module: annotations) */
char *nexpdf_export_xfdf(const NexPdfDocument *doc);
int32_t nexpdf_import_xfdf(NexPdfDocument *doc, const char *xfdf);
int32_t nexpdf_flatten_annotations(NexPdfDocument *doc, int32_t page_index /* < 0 = all */);
int32_t nexpdf_set_annotation_contents(NexPdfDocument *doc, uint32_t num, uint16_t generation, const char *contents);
/* Annotation flags (/F). flags_json: {"readonly":true,"print":false} changes only the flags it
 * names; ["print","locked"] sets exactly these; a number is the bitmask. Names: invisible, hidden,
 * print, nozoom, norotate, noview, readonly, locked, togglenoview, lockedcontents. XFDF import and
 * export keep them (flags="print,readonly"). 1 on success. */
int32_t nexpdf_set_annotation_flags(NexPdfDocument *doc, uint32_t num, uint16_t generation, const char *flags_json);
/* Colour, opacity and border width, then a new appearance: {"color":"#RRGGBB","opacity":0.5,
 * "border_width":2}, every key optional (a missing key keeps the current value). 1 on success. */
int32_t nexpdf_set_annotation_style(NexPdfDocument *doc, uint32_t num, uint16_t generation, const char *style_json);

/* Forms (module: forms) */
/* [{"name","kind","value","llx","lly","urx","ury","page","widgets":[{"num","gen","page","llx",...,
 * "on_state"}],"read_only","required"}]; page is the first widget's 0-based page or null, on_state
 * the export value of a check box / radio widget. Choice fields add "combo","editable",
 * "multi_select","options":[{"value","text"}] (export value, displayed text). Every field adds
 * "align" (left, center, right) and, from its /DA, "font_size" (null = auto) and "text_color"
 * ("#rrggbb"); text fields add "multiline","password","comb","scroll" and "max_len"; signature
 * fields add "signed" (digitally) and "has_appearance". */
char *nexpdf_form_fields_json(const NexPdfDocument *doc);
int32_t nexpdf_fill_form_field(NexPdfDocument *doc, const char *name, const char *value);
int32_t nexpdf_flatten_forms(NexPdfDocument *doc);
char *nexpdf_export_form_json(const NexPdfDocument *doc);
/* {"name":"text","check":true,"list":["a","b"]}; returns the fields set, -1 on malformed JSON or
 * when no named field exists. */
int32_t nexpdf_import_form_json(NexPdfDocument *doc, const char *json);
/* Form data interchange and scripts. nexpdf_fill_form_field runs the field's keystroke and
   validate scripts (AFNumber/AFDate/AFSpecial/AFRange) and then every calculation. */
int32_t nexpdf_recalculate_forms(NexPdfDocument *doc);
NexPdfBytes nexpdf_export_form_fdf(const NexPdfDocument *doc, const char *pdf_name);
int32_t nexpdf_import_form_fdf(NexPdfDocument *doc, const uint8_t *data, size_t len);
char *nexpdf_export_form_xfdf(const NexPdfDocument *doc, const char *pdf_name);
int32_t nexpdf_import_form_xfdf(NexPdfDocument *doc, const char *xfdf);

/* Pages (module: editor) */
int32_t nexpdf_append_document(NexPdfDocument *doc, const NexPdfDocument *other);
NexPdfDocument *nexpdf_extract_pages(const NexPdfDocument *doc, const uint32_t *indices, size_t count);
int32_t nexpdf_move_page(NexPdfDocument *doc, size_t from, size_t to);
int32_t nexpdf_crop_page(NexPdfDocument *doc, size_t page_index, double llx, double lly, double urx, double ury);

/* Bookmarks, layers, metadata (reading is always allowed; writing needs editor) */
/* Page labels (the numbers viewers show: i, ii, 1, 2, A-1…).
 * nexpdf_page_labels_json -> {"labels":["i","ii","1"],"ranges":[{"start":0,"style":"roman","prefix":"","first":1}]}
 * nexpdf_set_page_labels_json takes the ranges array ([] removes the labels); styles: decimal,
 * roman, ROMAN, letters, LETTERS, none. Returns 1 on success. */
char *nexpdf_page_labels_json(const NexPdfDocument *doc);
int32_t nexpdf_set_page_labels_json(NexPdfDocument *doc, const char *json);
/* nexpdf_outlines_json -> [{"title","page","target":"page"|"named"|"other"|"none","resolved",
 * "named"?,"legacy_name"?,"open","children":[...]}]: "named" is the name of a named destination,
 * "page" the page a target resolves to (0 when "resolved" is false). nexpdf_set_outlines_json
 * takes the same tree ("title" and "page" required): an item whose title and page match an item
 * at the same place keeps its destination (named destinations and views included), open state,
 * colour and style, so the output round-trips; "named" points an item at a named destination
 * and "open" sets whether its children show. [] removes the bookmarks. */
char *nexpdf_outlines_json(const NexPdfDocument *doc);
int32_t nexpdf_set_outlines_json(NexPdfDocument *doc, const char *json);
char *nexpdf_layers_json(const NexPdfDocument *doc);
int32_t nexpdf_set_layer_visible(NexPdfDocument *doc, uint32_t num, uint16_t generation, int32_t visible);
char *nexpdf_metadata_json(const NexPdfDocument *doc);
int32_t nexpdf_set_metadata(NexPdfDocument *doc, const char *title, const char *author,
                            const char *subject, const char *keywords /* NULL = keep; not UTF-8 = error */);

/* Security (module: security) */
#define NEXPDF_PERM_PRINT 1u
#define NEXPDF_PERM_MODIFY 2u
#define NEXPDF_PERM_COPY 4u
#define NEXPDF_PERM_ANNOTATE 8u
#define NEXPDF_PERM_FILL_FORMS 16u
#define NEXPDF_PERM_ASSEMBLE 32u
int32_t nexpdf_encrypt_with_permissions(NexPdfDocument *doc, const char *user_pw, const char *owner_pw, uint32_t permissions);
int32_t nexpdf_remove_watermarks(NexPdfDocument *doc);
int32_t nexpdf_add_header_footer(NexPdfDocument *doc, const char *header, const char *footer, double font_size);
int32_t nexpdf_add_bates(NexPdfDocument *doc, const char *prefix, uint64_t start, uint32_t digits);

/* Digital signatures (module: signatures). Keep the signed bytes as they are, or open them and save
   with nexpdf_save_bytes (an incremental update keeps the signatures valid); other saves break them.
   nexpdf_sign_pades signs invisibly with a new self-signed certificate, in a new field; for a
   visible signature or an existing field use nexpdf_sign_pkcs12 (p12 NULL = self-signed). */
NexPdfBytes nexpdf_sign_pades(const NexPdfDocument *doc, const char *signer, const char *reason, const char *location);
char *nexpdf_verify_signatures_json(const uint8_t *data, size_t len);
/* Production signatures. options_json: {"name","reason","location","contact","field","use_empty_field":false,"tsa_url",
   "ltv":true,"level":"B-B|B-T|B-LT|B-LTA","reserved":<bytes for the signature>,"policy","timestamp":{"hash","field","reserved"},
   "appearance":{"page":0,"rect":[llx,lly,urx,ury],"ink":"x,y;x,y|...","text":"..."},
   "allow_private_network":false,"allow_any_port":false}. Every signing call (nexpdf_sign_pkcs12,
   nexpdf_prepare_external_signature, nexpdf_external_signature_data_with_options,
   nexpdf_complete_external_signature) takes this one key set and rejects other keys.
   Network: TSA, OCSP and CRL requests go only to public addresses on ports 80 and 443 unless
   "allow_private_network" (loopback, private and link-local addresses) or "allow_any_port"
   allows more, for an on-premise PKI; leave them off when URLs can come from documents you did
   not make. The document time-stamp calls and nexpdf_add_ltv_with_options take the same two keys.
   "field": fully qualified name; an existing unsigned signature field of that name is signed in place
   (already signed, or not a signature field: error), another name creates that field. Without "field"
   a new "Signature<n>" field is added, unless "use_empty_field":true, which signs the first unsigned
   signature field (a new field when there is none). A signature put into an existing field uses its
   widget's page and rect, and gets the appearance (default text, or "appearance" ink/text) when the
   widget is visible. In a new field it is visible only with "appearance" (page, rect in PDF points;
   "text" lines may use {name} {date} {reason} {location}; "ink" strokes in 0..1, y down).
   p12 NULL = new self-signed certificate. Wrong password: empty result, last error "incorrect password".
   "policy": "icp-brasil-ad-rb" or "icp-brasil-ad-rt" (ICP-Brasil, DOC-ICP-15.03), or "icp-brasil" (AD-RB
   for level B-B, AD-RT for B-T and above): adds the signature-policy-identifier attribute and
   /Filter /PBAD_PAdES /SubFilter /PBAD.PAdES. AD-RT needs a time-stamp from an ICP-Brasil ACT.
   The verify functions return [{"field","signer","subject","sub_filter","algorithm","digest_ok",
   "signature_ok","covers_whole_document","reason","location","signing_time","claimed_signing_time",
   "proven_signing_time","timestamp","timestamp_time","timestamp_ok","timestamp_trusted",
   "timestamp_authority","chain":[...],"chain_ok","self_signed","trusted","cert_valid_at_signing",
   "cert_not_after","revocation","ltv","level","document_timestamp","pades_level","policy"}].
   "signing_time" is for display; "claimed_signing_time" is what the signer wrote (never trusted);
   "proven_signing_time" the time of a time-stamp whose authority is trusted ("timestamp_trusted":
   true; null when there is no time-stamp or no trust anchor to check it), the only time validity
   is judged at besides now. "timestamp_ok" only says the token is self-consistent.
   They report "policy": null or {"oid","name","hash_ok","icp_brasil","problems":[...]};
   ICP-Brasil signatures are checked against the bundled AC Raiz v5, v10, v11 and v12. */
char *nexpdf_pkcs12_info_json(const uint8_t *data, size_t len, const char *password);
NexPdfBytes nexpdf_sign_pkcs12(const NexPdfDocument *doc, const uint8_t *p12, size_t p12_len, const char *password, const char *options_json);
NexPdfBytes nexpdf_add_ltv(const uint8_t *data, size_t len);
/* nexpdf_add_ltv with options_json (nullable): {"allow_private_network":false,"allow_any_port":false}. */
NexPdfBytes nexpdf_add_ltv_with_options(const uint8_t *data, size_t len, const char *options_json);
/* External signing (HSM, smart card, cloud KMS, signing service), in two steps that need no
 * state in between. cert: signer certificate in PEM or DER, optionally followed by its chain.
 * 1. nexpdf_prepare_external_signature -> PDF with an empty signature (options as for
 *    nexpdf_sign_pkcs12: name, reason, location, field, appearance).
 * 2. nexpdf_external_signature_data -> bytes to sign (DER signed attributes; sign their
 *    SHA-256 on devices that take a digest). With a "policy", use
 *    nexpdf_external_signature_data_with_options and pass it (and "level") again.
 * 3. nexpdf_complete_external_signature -> signed PDF. algorithm: 0 RSA PKCS#1 v1.5 SHA-256,
 *    1 ECDSA SHA-256 (DER or raw r||s). options: {"tsa_url":"…","level":"B-T","ltv":true,"policy":"…"}. */
NexPdfBytes nexpdf_prepare_external_signature(const NexPdfDocument *doc, const uint8_t *cert, size_t cert_len,
                                              const char *options_json);
NexPdfBytes nexpdf_external_signature_data(const uint8_t *prepared, size_t len, const uint8_t *cert, size_t cert_len);
NexPdfBytes nexpdf_external_signature_data_with_options(const uint8_t *prepared, size_t len, const uint8_t *cert, size_t cert_len,
                                                        const char *options_json);
NexPdfBytes nexpdf_complete_external_signature(const uint8_t *prepared, size_t len, const uint8_t *cert, size_t cert_len,
                                               const uint8_t *signature, size_t signature_len, int32_t algorithm,
                                               const char *options_json);
char *nexpdf_verify_signatures_with_roots_json(const uint8_t *data, size_t len, const char *roots_pem);

/* Compare (always allowed) and optimise (module: editor) */
char *nexpdf_compare_json(const NexPdfDocument *a, const NexPdfDocument *b, double dpi);
NexPdfBytes nexpdf_compare_overlay_png(const NexPdfDocument *a, const NexPdfDocument *b, size_t page_index, double dpi);
char *nexpdf_optimize(NexPdfDocument *doc);
/* Subsets the embedded fonts to the glyphs the document uses (module: editor); JSON report. */
char *nexpdf_subset_fonts(NexPdfDocument *doc);

size_t nexpdf_trim_memory(NexPdfDocument *doc);
size_t nexpdf_memory_usage_bytes(const NexPdfDocument *doc);

void nexpdf_free_string(char *s);
void nexpdf_free_bytes(NexPdfBytes buf);


/* ---- Password-protected documents ---------------------------------------------------- */
/** Opens with a user or owner password (RC4/AES-128/AES-256). NULL on failure; last error is
 *  "password required" or "incorrect password" when the password is the problem. */
NexPdfDocument *nexpdf_open_bytes_with_password(const uint8_t *data, size_t len, const char *password);
/** {"encrypted","revision","owner","print","modify","copy","annotate","fill_forms","assemble"} */
char *nexpdf_security_json(const NexPdfDocument *doc);
/** Removes protection; needs owner access (opened with the owner password, or `password`). */
int32_t nexpdf_remove_password(NexPdfDocument *doc, const char *password);


/* ---- Handwritten signature ------------------------------------------------------------ */
/** Ink annotation with several strokes "x,y;x,y|x,y;x,y" (PDF points), subject "Signature".
 *  Visual only; use nexpdf_sign_pades for a cryptographic signature. */
int32_t nexpdf_add_ink_signature(NexPdfDocument *doc, size_t page_index, const char *color_hex, double stroke_width, const char *strokes);


/* ---- Attachments ---------------------------------------------------------------------- */
/** [{"name","description","mime","size","page"}]; page is null for document-level files. */
char *nexpdf_attachments_json(const NexPdfDocument *doc);
NexPdfBytes nexpdf_attachment_data(const NexPdfDocument *doc, const char *name);
int32_t nexpdf_add_attachment(NexPdfDocument *doc, const char *name, const uint8_t *data, size_t len, const char *mime, const char *description);
/* Content editing: text lines and images of the page itself. Ids from nexpdf_page_content_json
   stay valid until the next edit of that page. */
char *nexpdf_page_content_json(const NexPdfDocument *doc, size_t page);
int32_t nexpdf_edit_text(NexPdfDocument *doc, size_t page, const char *id, const char *change_json);
int32_t nexpdf_add_page_text(NexPdfDocument *doc, size_t page, const char *json);
int32_t nexpdf_delete_content(NexPdfDocument *doc, size_t page, const char *id);
int32_t nexpdf_transform_image(NexPdfDocument *doc, size_t page, const char *id, double llx, double lly, double urx, double ury);
int32_t nexpdf_replace_image(NexPdfDocument *doc, size_t page, const char *id, const uint8_t *rgb, size_t len, uint32_t width, uint32_t height);
int32_t nexpdf_remove_attachment(NexPdfDocument *doc, const char *name);
/** Paperclip annotation; (x, y) is the icon's top-left corner in PDF points. */
int32_t nexpdf_add_file_attachment_annot(NexPdfDocument *doc, size_t page_index, double x, double y, const char *name, const uint8_t *data, size_t len, const char *mime, const char *description);

/* ---- Templates ------------------------------------------------------------------------ */
/* Document generation from templates and JSON data (Conversion module). Syntax shared by every
   template kind: {{customer.name}}, {{total | currency:"EUR"}}, {{due | date:"yyyy-MM-dd"}},
   {{name | upper}}, {{#each items}}...{{/each}}, {{#if paid}}...{{else}}...{{/if}},
   {{% logo}} (image from base64). In Word templates a table row holding {{#each}} repeats per
   item and placeholders split over several runs are merged. data_json: a JSON object (NULL =
   {}). options_json (NULL = defaults): {"strict":false,"locale":"en","flatten":false,
   "fields":true,"text":true}; with strict a missing field fails the call and
   nexpdf_last_error names the field and the tag location, otherwise it renders empty. */
/** Fills a Word template and converts it to PDF. NULL on failure. */
NexPdfDocument *nexpdf_template_docx_to_pdf(const uint8_t *template_bytes, size_t len, const char *data_json, const char *options_json);
/** Fills a Word template; returns the new .docx (empty on failure). Free with nexpdf_free_bytes. */
NexPdfBytes nexpdf_template_docx_fill(const uint8_t *template_bytes, size_t len, const char *data_json);
/** Fills an HTML template (values HTML-escaped, {{{raw}}} not) and converts it to PDF. NULL on failure. */
NexPdfDocument *nexpdf_template_html_to_pdf(const char *html_utf8, const char *data_json, const char *options_json);
/** Fills a PDF template in place (modules: conversion and forms): AcroForm fields by name (dotted names follow the data),
 *  placeholders in page text lines, then flattens with {"flatten":true}. Rows that no longer
 *  fit break onto new pages; {"header_height":pt,"footer_height":pt} (default: no header, a
 *  72 pt footer) mark the text rows and graphics at the top / bottom edge that repeat in place
 *  on every page. Returns the number of fields and text lines filled, or -1. */
int32_t nexpdf_template_fill_pdf(NexPdfDocument *doc, const char *data_json, const char *options_json);

/* ---- signatures_lta ------------------------------------------------------------------- */
/* PAdES B-LTA document time-stamps (module: signatures). A document time-stamp is an
 * invisible signature field (/Type /DocTimeStamp, /SubFilter /ETSI.RFC3161) whose contents
 * are an RFC 3161 TimeStampToken over the whole file, added as an incremental update.
 * nexpdf_sign_pkcs12 / nexpdf_complete_external_signature also take "level":"B-B" | "B-T" |
 * "B-LT" | "B-LTA" (B-LTA needs "tsa_url"; "timestamp":{"hash","field","reserved"} configures
 * its document time-stamp). nexpdf_verify_signatures_* report "document_timestamp" (true for
 * time-stamps: "signer" is the TSA, "digest_ok" checks the message imprint, "trusted" the TSA
 * chain against the roots) and "pades_level" ("B-B", "B-T", "B-LT", "B-LTA") per entry. */
/** Adds a document time-stamp from a TSA. options: {"tsa_url":"http://…" (required),
 *  "hash":"SHA-256"|"SHA-384"|"SHA-512","field":"Timestamp1","reserved":16384,"ltv":true,
 *  "allow_private_network":false,"allow_any_port":false}.
 *  With "ltv" the certificates / OCSP / CRLs of every earlier signature and time-stamp go
 *  into /DSS first: B-LTA after a B-T signature, or archive renewal of a B-LTA file. */
NexPdfBytes nexpdf_add_document_timestamp(const NexPdfDocument *doc, const char *options_json);
/** nexpdf_add_document_timestamp for the bytes of a PDF file (e.g. straight from nexpdf_sign_pkcs12). */
NexPdfBytes nexpdf_add_document_timestamp_bytes(const uint8_t *data, size_t len, const char *options_json);
/* Document time-stamp from your own TSA or HSM, in steps that need no state in between:
 * 1. nexpdf_prepare_document_timestamp -> PDF with an empty time-stamp (options as above,
 *    without tsa_url).
 * 2. nexpdf_document_timestamp_request -> DER TimeStampReq (hash NULL = SHA-256), to POST as
 *    application/timestamp-query.
 * 3. nexpdf_complete_document_timestamp -> time-stamped PDF; token is the DER TimeStampResp or
 *    TimeStampToken, which must verify and match the document. */
NexPdfBytes nexpdf_prepare_document_timestamp(const NexPdfDocument *doc, const char *options_json);
NexPdfBytes nexpdf_document_timestamp_request(const uint8_t *prepared, size_t len, const char *hash);
NexPdfBytes nexpdf_complete_document_timestamp(const uint8_t *prepared, size_t len, const uint8_t *token, size_t token_len);

/* Comment threads (module: annotations). Annotations are named by num / generation as in
 * nexpdf_annotations_json. */
/** Reply by author to an annotation (or to another reply). Returns the reply's object number
 *  (generation 0), or 0. */
int32_t nexpdf_reply_to_annotation(NexPdfDocument *doc, size_t page_index, uint32_t num, uint16_t generation, const char *author, const char *text);
/** The thread under an annotation, oldest first, replies to replies included:
 *  [{"num","gen","in_reply_to":{"num","gen"},"author","date" (ISO 8601),"text","state","state_model"}].
 *  state / state_model are null for plain replies. NULL on failure. */
char *nexpdf_annotation_replies_json(const NexPdfDocument *doc, size_t page_index, uint32_t num, uint16_t generation);
/** Sets a reviewer's state: "Accepted", "Rejected", "Cancelled", "Completed", "None" (Review)
 *  or "Marked", "Unmarked" (Marked), as a hidden state reply. Returns its object number, or 0. */
int32_t nexpdf_set_annotation_state(NexPdfDocument *doc, size_t page_index, uint32_t num, uint16_t generation, const char *author, const char *state);

/* ---- Structured data extraction ------------------------------------------------------- */
/* Offline and deterministic; gated by the Conversion license module. Each returns JSON (free
 * with nexpdf_free_string) or NULL on error (see nexpdf_last_error). Boxes are
 * [llx,lly,urx,ury] in PDF points; pages are 0-based. */
/** Tables of page_index (or of every page when page_index < 0): ruled tables from the page's
 *  lines and rectangles (merged cells as row_span / col_span; missing column lines inferred from
 *  the text) and unruled tables from column-aligned words. Returns {"tables":[{"page","bbox",
 *  "kind":"ruled"|"unruled","n_rows","n_cols","header_rows","rotation","pages","row_pages",
 *  "rows":[[{"text","bbox","row","col","row_span","col_span"}]],"csv","markdown"}]}. Rotated
 *  tables report their text direction in "rotation" (degrees); over every page, a table that
 *  continues on the next page is merged ("pages", and "row_pages" per row). options_json may be
 *  NULL: {"ruled":true,"unruled":true,"min_unruled_lines":2,"merge_pages":true}. */
char *nexpdf_extract_tables_json(const NexPdfDocument *doc, int32_t page_index, const char *options_json);
/** Label / value pairs from the layout ("Invoice no.: 123", a label above its value, labelled
 *  cells) and typed entities (date, amount with currency, iban, email, phone, vat) with
 *  normalised values. Returns {"pairs":[{"key","name","value","type","normalized","currency"?,
 *  "page","key_bbox","value_bbox","source"}],"entities":[{"type","text","normalized",
 *  "currency"?,"page","bbox"}]}. options_json may be NULL: {"pages":[0],"date_order":"dmy"|"mdy"}. */
char *nexpdf_extract_key_values_json(const NexPdfDocument *doc, const char *options_json);
/** A prompt for extracting schema_json (JSON Schema, or shorthand like {"total":"number",
 *  "date":"date","items":[{"description":"string"}]}) with the language model of your choice:
 *  page text in reading order, tables as Markdown and detected key-values. Returns {"system",
 *  "prompt","response_schema","pages","truncated","chars"}; send system + prompt to the model.
 *  options_json may be NULL: {"max_chars":60000,"pages":[...],"tables":true,"key_values":true,
 *  "instructions":"..."}. The engine makes no network calls. */
char *nexpdf_extraction_prompt_json(const NexPdfDocument *doc, const char *schema_json, const char *options_json);
/** Validates and coerces a model's answer (JSON, fenced JSON or JSON in prose) against
 *  schema_json: types, required fields, enums, number and date normalisation. With doc (may be
 *  NULL) each value is grounded on the pages. Returns {"valid","value","errors":[{"path",
 *  "message"}],"warnings":[...],"fields":[{"path","value","found","page"?,"bbox"?,
 *  "match":"exact"|"normalized"}]}. */
char *nexpdf_extraction_validate_json(const NexPdfDocument *doc, const char *schema_json, const char *answer_json);
/** Classifies the document into one of labels_json (["invoice","contract"] or
 *  [{"label","keywords":[...],"description"}]; known labels have built-in keywords). Returns
 *  {"label"|null,"scores":[{"label","score","confidence","matched"}],"system","prompt",
 *  "response_schema"}, the prompt being for LLM classification. */
char *nexpdf_classify_document_json(const NexPdfDocument *doc, const char *labels_json);
/* ---- xfa ---- */
/* XFA forms (module: forms). Data paths are dotted data-DOM names with an index for repeated
   siblings ("form1.item[1].qty"); AcroForm fields made from XFA are named by SOM
   ("form1[0].item[1].qty[0]"). Scripts (FormCalc/JavaScript) run when data is imported and
   when the form is converted or flattened (initialize, calculate, validate, …). */
/** {"has_xfa","dynamic","field_count","acroform_field_count","data_value_count","packets":[…]} */
char *nexpdf_xfa_info_json(const NexPdfDocument *doc);
/** format "xml" (default when NULL: the data document, <form1>…</form1>) or "json" (flat
 *  {"path":"value"}). NULL when the document has no XFA. */
char *nexpdf_xfa_export_data(const NexPdfDocument *doc, const char *format);
/** XML replaces the data; JSON (flat paths or nested objects) sets the given values, creating
 *  repeated groups. Static forms get their AcroForm fields updated too. Values imported, or -1. */
int32_t nexpdf_xfa_import_data(NexPdfDocument *doc, const char *data, const char *format);
/** Converts to a plain AcroForm PDF and removes XFA; dynamic forms are laid out from the
 *  template into new pages. Number of AcroForm fields, or -1. */
int32_t nexpdf_xfa_to_acroform(NexPdfDocument *doc);
/** Converts and flattens: a plain PDF with the values drawn. Flattened widgets, or -1. */
int32_t nexpdf_xfa_flatten(NexPdfDocument *doc);
/** Removes XFA, keeping the AcroForm fields and pages: 1 removed, 0 no XFA, -1 error. */
int32_t nexpdf_xfa_remove(NexPdfDocument *doc);
/** Converts to AcroForm with options_json {"scripts":true,"flatten":false} (NULL: defaults).
 *  Returns {"flattened","fields","pages","warnings":[…],"validation_errors":[{"som","test",
 *  "severity","message"}]}, NULL on error. */
char *nexpdf_xfa_to_acroform_json(NexPdfDocument *doc, const char *options_json);
/** Runs initialize/calculate/validate and stores calculated values in the data. Returns
 *  {"data_changed","warnings":[…],"validation_errors":[…]}, NULL on error. */
char *nexpdf_xfa_run_scripts_json(NexPdfDocument *doc);
/** Registers a TrueType/OpenType font (or .ttc) used for text the bundled fonts cannot show
 *  (CJK, Arabic, …) when XFA forms are laid out; the data is copied. 1, or -1. */
int32_t nexpdf_register_fallback_font(const uint8_t *data, size_t len);
/* ---- compare_words -------------------------------------------------------------------- */
/** Word-level text comparison of a (old) and b (new) (module: viewer). options_json may be NULL:
 *  {"ignore_case":false,"ignore_punctuation":false,"detect_moves":true,"min_move_words":3,
 *   "align":"document"|"index","page_map":[[old_page,new_page],…]}. Returns
 *  {"pages_old","pages_new","summary":{"words_old","words_new","words_equal","inserted","deleted",
 *   "replaced","moved","words_inserted","words_deleted","words_moved","similarity","truncated"},
 *   "changes":[{"type":"inserted"|"deleted"|"replaced"|"moved","old_text","new_text","old_page",
 *   "new_page","old_rects":[{"page","rect":[llx,lly,urx,ury]}],"new_rects":[…]}]}. */
char *nexpdf_compare_text_json(const NexPdfDocument *a, const NexPdfDocument *b, const char *options_json);
/** The comparison as a new PDF with highlight annotations (module: viewer): deleted words red on
 *  the old pages, inserted green on the new pages, moved blue. Options: those above plus
 *  "output":"both" (old pages then new pages, default)|"old"|"new"|"side_by_side" (one wide page
 *  per page pair, marks burnt in), "author", "deleted_color"/"inserted_color"/"moved_color"
 *  ("#RRGGBB"). Open the result with nexpdf_open_bytes. */
NexPdfBytes nexpdf_compare_annotate(const NexPdfDocument *a, const NexPdfDocument *b, const char *options_json);

/* ---- barcodes ------------------------------------------------------------------------- */
/** Renders page_index (every page when < 0) and reads its barcodes (module: conversion).
 *  options_json may be NULL: {"formats":["qr_code","data_matrix","aztec","pdf_417","code_128",
 *  "code_39","code_93","ean_13","ean_8","upc_a","upc_e","itf","codabar",…],"dpi":200,
 *  "try_harder":true,"pure_barcode":false,"multiple":true,"tile_scan":true}. Returns
 *  [{"format","text","bytes_base64","page","rect":[llx,lly,urx,ury],"points":[[x,y],…]}] in PDF
 *  points; bytes_base64 is the raw payload of 2D codes, null for linear codes. */
char *nexpdf_read_barcodes_json(const NexPdfDocument *doc, int32_t page_index, const char *options_json);
/** Same for a PNG or JPEG image (module: conversion); rect and points in pixels (origin top-left),
 *  page null. */
char *nexpdf_read_barcodes_image_json(const uint8_t *data, size_t len, const char *options_json);
/** Draws text as a vector barcode (white background, quiet zone) into the rectangle in PDF points
 *  (module: editor). format: "qr_code", "data_matrix", "aztec", "pdf_417", "code_128",
 *  "code_39", "code_93", "ean_13" (12 digits + computed check digit, or 13), "ean_8", "upc_a",
 *  "upc_e", "itf", "codabar", "telepen". EAN / UPC get their digits printed under the bars. */
int32_t nexpdf_add_barcode(NexPdfDocument *doc, size_t page_index, double llx, double lly, double urx, double ury,
                           const char *format, const char *text);

/* ---- OCR models ----------------------------------------------------------------------- */
/* Neural OCR for any script on every platform (module: ocr): PaddleOCR-style ONNX models the
   app loads at run time (none are bundled; see crates/nexpdf-ocr/MODELS.md). Load one text
   detection model and a recognition model per script; nexpdf_ocr then uses them when its
   "languages" match ("engine":"auto" or "neural"), with right-to-left lines in logical order
   and vertical CJK columns. Builds without the `neural` feature fail to load models. */
/** Loads an ONNX model and registers it. `options_json`: {"kind":"detection"|"recognition"|"classification",
 *  "languages":"ar+fa+ur","name":"arabic","input_height":48,"max_side":1536}. A recognition
 *  model needs its character dictionary (UTF-8, one symbol per line); a detection model takes
 *  NULL, and so does a text-direction classifier (0°/180°). A model of the same kind and name replaces the earlier one. 1, or 0 (last error). */
int32_t nexpdf_ocr_load_model(const char *options_json, const uint8_t *model, size_t model_len, const char *dictionary);
/** [{"kind","name","languages":["ar",...],"symbols","size"}] */
char *nexpdf_ocr_models_json(void);
/** Unloads the models of any of `languages` ("ar+fa"); NULL or "" unloads all. Count removed. */
int32_t nexpdf_ocr_unload_models(const char *languages);
/* ---- sync ----------------------------------------------------------------------------- */
/* NexPDF Sync JSON (module: annotations): annotations, comments/replies, form field values and
 * bookmarks as records with stable ids (/NM is assigned when missing), each versioned with a
 * Lamport clock plus client id; deletes are tombstones. Format: crates/nexpdf-annot/SYNC.md.
 * Edits made with any other call are picked up automatically on the next export or apply. */
/** Changes (from any client) with a Lamport clock above since_version:
 *  {"format":"nexpdf-sync/1","client","clock","changes":[{"id","type","version":{"lamport","client"},"deleted","hash","data"}]}. */
char *nexpdf_sync_export_json(NexPdfDocument *doc, uint64_t since_version);
/** Only the changes made under this document's client id above since_version (what a client
 *  pushes); pass the returned "clock" as since_version next time. */
char *nexpdf_sync_export_local_json(NexPdfDocument *doc, uint64_t since_version);
/** Applies remote changes, last writer wins per record (higher Lamport clock, then higher
 *  client id). Form field records also need the forms module: without it each is listed in
 *  "errors" and not applied. Returns {"ok","clock","applied":[ids],"ignored":[ids],"conflicts":[{"id","winner","local","remote"}],"errors":[{"id","error"}]}. */
char *nexpdf_sync_apply_json(NexPdfDocument *doc, const char *changes_json);
/** Every record with its version, base records and tombstones included. */
char *nexpdf_sync_snapshot_json(NexPdfDocument *doc);
/** Client id ([A-Za-z0-9-_.:@], 1-64) this copy versions its changes under. Returns 1 on success. */
int32_t nexpdf_sync_set_client_id(NexPdfDocument *doc, const char *client_id);
/* ---- conformance ---------------------------------------------------------------------- */
/** Rule-based PDF/A validation (ISO 19005-1 to -4). level: "1a" "1b" "2a" "2b" "2u" "3a" "3b"
 *  "3u" "4" "4e" "4f" (also "PDF/A-2b"); NULL or "" uses the level the document declares, else 2b.
 *  Returns {"compliant":bool,"level":"PDF/A-2b","failures":[{"clause":"6.2.11.4.1","message",
 *  "page":1|null,"object":"12 0 R"|null}]}, NULL on failure. Free with nexpdf_free_string. */
char *nexpdf_validate_pdfa_json(const NexPdfDocument *doc, const char *level);
/** PDF/UA validation (ISO 14289): the part the document declares (2 selects PDF/UA-2), else
 *  PDF/UA-1. Same JSON as nexpdf_validate_pdfa_json with "level" "PDF/UA-1" or "PDF/UA-2". */
char *nexpdf_validate_pdfua_json(const NexPdfDocument *doc);
/** Converts to a PDF/A level (as above; NULL or "" is 2b). Level A tags the document first.
 *  1 when the result validates against the level; 0 otherwise, and nexpdf_last_error() lists
 *  the clauses still failed (the fixes that could be made are kept). */
int32_t nexpdf_convert_pdfa_level(NexPdfDocument *doc, const char *level);
/* ---- online_signing ------------------------------------------------------------------- */
/* Signing levels whose network part your app does (module: signatures): for WebAssembly, which
 * has no network, and for apps with their own HTTP client (proxies, authentication). Sign at
 * B-B first (nexpdf_sign_pkcs12 takes "reserved":<bytes> to leave room for the time-stamp;
 * prepared external signatures already have it), then:
 * B-T: nexpdf_signature_timestamp_request -> POST it to the TSA as application/timestamp-query
 *      -> nexpdf_add_signature_timestamp with the answer. Before any other change to the file.
 * B-LT: nexpdf_ltv_requests_json, fetch each request, call it again with the answers until it
 *      returns [], then nexpdf_add_ltv_with_responses (same /DSS as nexpdf_add_ltv).
 * B-LTA: then a document time-stamp (nexpdf_prepare_document_timestamp and the next steps). */
/** DER TimeStampReq over the value of the last signature (hash NULL = SHA-256). The signature
 *  must cover the whole file. Free with nexpdf_free_bytes. */
NexPdfBytes nexpdf_signature_timestamp_request(const uint8_t *data, size_t len, const char *hash);
/** Stores a DER TimeStampResp or TimeStampToken in the last signature (signed bytes unchanged).
 *  The token must verify and be issued for that signature. Returns the PDF. */
NexPdfBytes nexpdf_add_signature_timestamp(const uint8_t *data, size_t len, const uint8_t *token, size_t token_len);
/** HTTP requests nexpdf_add_ltv still needs: [{"method":"POST","url","content_type","body":"<base64>"}]
 *  given responses_json (NULL at first): the same objects plus "response":"<base64>" or, for a
 *  request that failed, "error":"HTTP 404". [] when nothing is missing. */
char *nexpdf_ltv_requests_json(const uint8_t *data, size_t len, const char *responses_json);
/** nexpdf_add_ltv with the fetched answers (missing ones count as failed): adds /DSS as an
 *  incremental update and returns the PDF. */
NexPdfBytes nexpdf_add_ltv_with_responses(const uint8_t *data, size_t len, const char *responses_json);

/* ---- text geometry -------------------------------------------------------------------- */
/** The words of page_index with exact boxes from the fonts' glyph widths and the text state:
 *  {"page","words":[{"text","bbox":[llx,lly,urx,ury],"quad":[x0,y0,x1,y1,x2,y2,x3,y3],"font",
 *  "size","angle","line"}]}; quad runs baseline start, baseline end, top end, top start, so it
 *  follows rotated text. options_json may be NULL; {"glyphs":true} adds "glyphs":[{"text",
 *  "bbox","quad","code"}]. NULL on failure. Free with nexpdf_free_string. */
char *nexpdf_page_words_json(const NexPdfDocument *doc, size_t page_index, const char *options_json);
/** Draws text as a vector barcode like nexpdf_add_barcode (module: editor), with options_json
 *  (may be NULL): {"human_readable":"auto"|"always"|"never","quiet_zone":10,"background":true,
 *  "color":"#000000"}. "auto" prints the digits under EAN-13, EAN-8, UPC-A and UPC-E in the
 *  standard layout; "always" also prints the text under other linear codes. Returns 1 on success. */
int32_t nexpdf_add_barcode_ex(NexPdfDocument *doc, size_t page_index, double llx, double lly, double urx, double ury,
                              const char *format, const char *text, const char *options_json);
/* ---- templates & signatures (wave 2) ------------------------------------------------- */
/** nexpdf_template_docx_fill with options_json (NULL = defaults): "strict" (a missing field
 *  fails, naming it and where the tag is) and "locale" (en, pt, pt-BR, es, fr, de, it, nl, ...:
 *  month/day names and separators of date, number, currency and percent). Returns the filled
 *  .docx, empty on failure. Free with nexpdf_free_bytes. */
NexPdfBytes nexpdf_template_docx_fill_with(const uint8_t *template_bytes, size_t len, const char *data_json, const char *options_json);
/** Full PAdES-B-LTA validation: for every document time-stamp, whether the /DSS of the revision
 *  it time-stamps holds every certificate and revocation entry (OCSP / CRL) for the chains of
 *  the earlier signatures, their signature time-stamp authorities and earlier document
 *  time-stamps. trust_roots_pem (nullable): PEM roots that need not be in the /DSS. Returns
 *  {"complete":bool,"timestamps":[{"field","time","valid","has_dss","complete","covers":[field],
 *  "issues":[{"field","role":"signer"|"signature-timestamp"|"document-timestamp","subject",
 *  "kind":"missing-certificate"|"missing-revocation"|"revoked"|"ocsp-bad-signature"|
 *  "ocsp-unauthorized-responder"|"ocsp-untrusted-responder"|"ocsp-not-current"|
 *  "ocsp-unknown-status"}]}]}. OCSP responses are verified: signature, responder (the issuing
 *  CA or a certificate it delegated with id-kp-OCSPSigning), responder chain to the roots,
 *  thisUpdate/nextUpdate around the time-stamp that protects the /DSS, and status; a rejected
 *  response is reported with its reason plus "missing-revocation" unless other data covers
 *  the certificate. NULL on failure. Free with nexpdf_free_string. */
char *nexpdf_validate_lta_json(const uint8_t *data, size_t len, const char *trust_roots_pem);
/** A time-stamp authority given by the application. The callback receives the DER RFC 3161
 *  TimeStampReq (request, len) and user_data, writes a pointer to the DER TimeStampResp or
 *  TimeStampToken in *out_token and its length in *out_len, and returns 0 (non-zero fails the
 *  NexPDF call with "TSA callback failed (code N)"). NexPDF copies the answer as soon as the
 *  callback returns and never frees it: the buffer stays the caller's, valid at least until
 *  the callback returns, and may be freed once the NexPDF call that triggered it returns. */
typedef int32_t (*NexPdfTsaCallback)(const uint8_t *request, size_t len, void *user_data, const uint8_t **out_token, size_t *out_len);
/** Registers callback (NULL unregisters) process-wide. Used when no "tsa_url" is given by
 *  nexpdf_add_document_timestamp, nexpdf_add_document_timestamp_bytes, and by nexpdf_sign_pkcs12
 *  / nexpdf_complete_external_signature with "level" B-T, B-LT or B-LTA (without a level they
 *  stay B-B). "tsa_url" always wins.
 *  Threads: the callback may run on any thread calling NexPDF, several calls at once, so it must
 *  be thread-safe. Replacing or unregistering waits until every call running the previous
 *  callback has returned: afterwards the old callback and user_data are no longer used and may
 *  be freed. Calling nexpdf_set_tsa_callback from inside the callback is refused (it would wait
 *  for itself): the callback stays unchanged and nexpdf_last_error says why (NULL = success).
 *  A call that had chosen the callback when it was unregistered fails with "the TSA callback
 *  was unregistered". Declared extern: the SDK generators skip it (function pointers are bound
 *  by hand per language). */
extern void nexpdf_set_tsa_callback(NexPdfTsaCallback callback, void *user_data);

/* ---- standards (PDF/A conversion report, PDF/UA conversion) ---------------------------- */
/** Converts to a PDF/A level ("1a" ... "4f"; NULL or "" is 2b) and returns the report:
 *  {"level","compliant","fixed":[...],"substitutions":[{"original","substitute","exact",
 *  "widths_adjusted"}],"remaining":[{"clause","message","page","object"}]}. flatten_dpi: the
 *  resolution PDF/A-1 transparency is flattened at (<= 0 selects 300); substitute_fonts 0
 *  leaves non-embedded non-standard fonts alone. NULL on failure. Free with nexpdf_free_string. */
char *nexpdf_convert_pdfa_json(NexPdfDocument *doc, const char *level, double flatten_dpi, int32_t substitute_fonts);
/** Converts to PDF/UA-1 or PDF/UA-2 (part 1 or 2): tags an untagged document, embeds fonts and,
 *  for part 2, uses the PDF 2.0 structure namespace, structure destinations and the annotation
 *  rules. lang (NULL or "" is "en-US") applies when the document has no language. Returns
 *  {"profile","compliant","fixed":[...],"warnings":[...],"substitutions":[...],"remaining":[...]},
 *  NULL on failure. Free with nexpdf_free_string. */
char *nexpdf_convert_pdfua_json(NexPdfDocument *doc, int32_t part, const char *lang);
/** Validates against PDF/UA-1 or PDF/UA-2 (part 1 or 2) whatever the document declares. Same
 *  JSON as nexpdf_validate_pdfua_json. NULL on failure. Free with nexpdf_free_string. */
char *nexpdf_validate_pdfua_part_json(const NexPdfDocument *doc, int32_t part);
/** Registers TrueType font data for PDF/A and PDF/UA font substitution (non-embedded fonts with
 *  the same PostScript or family name use it). Returns the PostScript name, or NULL when the
 *  data is not a TrueType font with glyf outlines. Free with nexpdf_free_string. */
char *nexpdf_register_substitute_font(const uint8_t *data, size_t len);

/* ---- office_ext (Excel conversion with a fixed clock) --------------------------------- */
/** Converts an Excel (.xlsx) workbook into a new PDF document; NOW() and TODAY() in formulas
 *  without a cached value return the wall-clock time clock_unix_seconds (seconds from
 *  1970-01-01 00:00, fractions allowed, no time zone applied). NULL on error (module:
 *  conversion). */
NexPdfDocument *nexpdf_open_xlsx_with_clock(const uint8_t *data, size_t len, double clock_unix_seconds);

/* ---- docx_options (Word conversion with comments and tracked-change options) ---------- */
/** Converts a Word (.docx) document into a new PDF document. options_json (NULL or "" =
 *  defaults): {"show_comments": false, "show_revisions": false}. show_comments draws the
 *  comments in balloons in a markup area at the right of each page (the page content scaled
 *  down, as Word prints with markup); comments are always exported as PDF text annotations
 *  anchored at the commented text. show_revisions shows tracked changes as markup (coloured
 *  underlined insertions, struck deletions, change bars) instead of the final document.
 *  NULL on error (module: conversion). */
NexPdfDocument *nexpdf_open_docx_with_options_json(const uint8_t *data, size_t len, const char *options_json);

/* ---- office_edit (editing Excel and Word files without Office) --------------------------- */
/** Sets cells of an Excel (.xlsx) workbook, recalculates every formula and returns the new
 *  workbook; empty on failure (module: conversion). Styles, merged cells, charts and every part
 *  not edited are kept. edits_json: {"sheet": "Budget", "edits": [{"cell": "C2", "value": 6.5},
 *  {"cell": "Summary!B1", "value": "=SUM(Budget!D1:D3)"}, {"cell": "A9", "text": "=as text"},
 *  {"cell": "B3", "value": null}], "ranges": [{"start": "A10", "rows": [["Tea", 2, "=B10*3"]]}],
 *  "recalculate": true, "clock_unix_seconds": 1767225600, "rand_seed": 7} (or just the edits
 *  array). A value is a number, true/false, text (text starting with "=" is a formula) or null
 *  (clears the cell); "formula" and "text" say which explicitly. Shared formulas are expanded
 *  when one of their cells changes; changing a cell inside an array formula other than its first
 *  cell fails. Free with nexpdf_free_bytes. */
NexPdfBytes nexpdf_xlsx_edit(const uint8_t *data, size_t len, const char *edits_json);
/** The cells of an Excel (.xlsx) workbook: {"sheets": [{"name": "Budget", "cells": [{"cell":
 *  "B2", "row": 2, "col": 1, "type": "number", "value": 3, "formula": "SUM(B1:B1)"}]}]}; type is
 *  number, text, bool or error (value is then the error, such as "#DIV/0!"). options_json (NULL
 *  = all cells, values cached in the file): {"sheet": "Budget", "range": "A1:D20",
 *  "recalculate": false, "clock_unix_seconds": ..., "rand_seed": ...}. NULL on failure (module:
 *  conversion). Free with nexpdf_free_string. */
char *nexpdf_xlsx_cells_json(const uint8_t *data, size_t len, const char *options_json);
/** Applies text operations to a Word (.docx) document and returns the new document; empty on
 *  failure (module: conversion). ops_json is an array run in order: {"op": "replace", "find":
 *  "{{client}}", "replace": "ACME", "match_case": true, "required": false} (body, headers,
 *  footers and notes, also across runs; the text takes the format where the match starts),
 *  {"op": "set_text", "paragraph": 0, "text": "..."}, {"op": "insert", "after": 3 | "before": 3 |
 *  "at": "start" | "end", "text": "...", "style": "Heading2"} (without style it copies the
 *  neighbouring paragraph's settings), {"op": "delete", "paragraph": 5}. Paragraph indices are
 *  those of nexpdf_docx_paragraphs_json, as the previous operations left them; \n in text is a
 *  line break, \t a tab. Free with nexpdf_free_bytes. */
NexPdfBytes nexpdf_docx_edit(const uint8_t *data, size_t len, const char *ops_json);
/** The paragraphs of a Word (.docx) document, table cells included: [{"index": 0, "style":
 *  "Title", "text": "...", "in_table": false}]. NULL on failure (module: conversion). Free with
 *  nexpdf_free_string. */
char *nexpdf_docx_paragraphs_json(const uint8_t *data, size_t len);

/* ---- forms on the page (signature pictures) ------------------------------------------- */
/** Shows a picture (a drawn, typed or scanned signature) in the signature field `name`, without
 *  signing it digitally: rgba holds width x height RGBA pixels (transparent pixels stay
 *  transparent), scaled to fit every widget of the field and centred. A later digital signature
 *  into the field replaces it. nexpdf_form_fields_json reports it as "has_appearance". Returns
 *  1, 0 on error (module: forms). */
int32_t nexpdf_set_signature_appearance(NexPdfDocument *doc, const char *name, const uint8_t *rgba, size_t len, uint32_t width, uint32_t height);

#ifdef __cplusplus
}
#endif

#endif /* NEXPDF_H */
