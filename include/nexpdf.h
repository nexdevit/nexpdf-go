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
 * Calls that need a module the license lacks fail (0 / NULL) and set nexpdf_last_error. */
int32_t nexpdf_license_activate(const char *key_or_xml, const char *platform, const char *app_id);
char *nexpdf_license_status_json(void);
char *nexpdf_last_error(void);
void nexpdf_clear_error(void);
/* The whole API behind one JSON call, for bridges that only pass strings (React Native, RPC):
 * {"fn":"to_xlsx","args":[handle]} -> {"ok":true,"result":...} | {"ok":false,"error":"..."}.
 * Documents are handle numbers, byte buffers base64; {"fn":"close","args":[h]} frees a handle.
 * Never NULL; free with nexpdf_free_string. */
char *nexpdf_invoke(const char *request_json);
NexPdfDocument *nexpdf_open_bytes(const uint8_t *data, size_t len);
NexPdfDocument *nexpdf_from_html(const char *html);
NexPdfBytes nexpdf_save_bytes(const NexPdfDocument *doc);
/* Linearized ("Fast Web View") PDF: the first page shows before the download ends. */
NexPdfBytes nexpdf_save_linearized(const NexPdfDocument *doc);
void nexpdf_free(NexPdfDocument *doc);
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
 * appends). Returns the number of pages added, -1 on error. */
int32_t nexpdf_insert_image_pages(NexPdfDocument *doc, size_t index, const uint8_t *data, size_t len);
/* OCR: recognise scanned pages and add a searchable text layer. options_json may be NULL:
 * {"engine":"auto|builtin|tesseract","languages":"por+eng","dpi":300,"pages":[0],"force":false}
 * Returns a JSON report (free with nexpdf_free_string) or NULL. */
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
int32_t nexpdf_encrypt_aes256(NexPdfDocument *doc, const char *user_pw, const char *owner_pw);
int32_t nexpdf_convert_pdfa(NexPdfDocument *doc);
int32_t nexpdf_convert_pdfx(NexPdfDocument *doc);
int32_t nexpdf_reverse_pages(NexPdfDocument *doc);
int32_t nexpdf_rotate_page(NexPdfDocument *doc, size_t page_index, int32_t degrees);
int32_t nexpdf_delete_page(NexPdfDocument *doc, size_t page_index);
int32_t nexpdf_add_blank_page(NexPdfDocument *doc);

/* Overprint simulation for later renders: 0 = PDF/X documents only (default), 1 = always, 2 = never. */
int32_t nexpdf_set_overprint(NexPdfDocument *doc, int32_t mode);
NexPdfBytes nexpdf_render_page_png(const NexPdfDocument *doc, size_t page_index, double dpi);
NexPdfBytes nexpdf_render_thumb_png(const NexPdfDocument *doc, size_t page_index, uint32_t max_dim);
double nexpdf_page_width(const NexPdfDocument *doc, size_t page_index);
double nexpdf_page_height(const NexPdfDocument *doc, size_t page_index);
/* Page width/height are the displayed size: crop box, rotation and /UserUnit applied.
 * nexpdf_page_view_json adds the rotation, the crop box and the PDF -> display matrix. */
char *nexpdf_page_view_json(const NexPdfDocument *doc, size_t page_index);

int32_t nexpdf_add_annotation(NexPdfDocument *doc, size_t page_index, const char *kind,
                              const char *color_hex, double opacity, const char *contents,
                              double llx, double lly, double urx, double ury);
int32_t nexpdf_add_ink(NexPdfDocument *doc, size_t page_index, const char *color_hex,
                       double stroke_width, double opacity, const char *coords);
int32_t nexpdf_add_line(NexPdfDocument *doc, size_t page_index, const char *kind, const char *color_hex,
                        double opacity, double stroke_width, double x1, double y1, double x2, double y2);
char *nexpdf_annotations_json(const NexPdfDocument *doc, size_t page_index);
int32_t nexpdf_remove_annotation(NexPdfDocument *doc, size_t page_index, uint32_t num, uint16_t generation);
int32_t nexpdf_move_annotation(NexPdfDocument *doc, uint32_t num, uint16_t generation, double dx, double dy);
char *nexpdf_search_json(const NexPdfDocument *doc, const char *query);
char *nexpdf_page_blocks_json(const NexPdfDocument *doc, size_t page_index);
int32_t nexpdf_edit_text_block(NexPdfDocument *doc, size_t page_index, const char *text,
                               const char *color_hex, double font_size, int32_t bold, int32_t italic,
                               int32_t replace_existing, double llx, double lly, double urx, double ury);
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

/* Forms (module: forms) */
char *nexpdf_form_fields_json(const NexPdfDocument *doc);
int32_t nexpdf_fill_form_field(NexPdfDocument *doc, const char *name, const char *value);
int32_t nexpdf_flatten_forms(NexPdfDocument *doc);
char *nexpdf_export_form_json(const NexPdfDocument *doc);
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
char *nexpdf_outlines_json(const NexPdfDocument *doc);
int32_t nexpdf_set_outlines_json(NexPdfDocument *doc, const char *json);
char *nexpdf_layers_json(const NexPdfDocument *doc);
int32_t nexpdf_set_layer_visible(NexPdfDocument *doc, uint32_t num, uint16_t generation, int32_t visible);
char *nexpdf_metadata_json(const NexPdfDocument *doc);
int32_t nexpdf_set_metadata(NexPdfDocument *doc, const char *title, const char *author,
                            const char *subject, const char *keywords /* NULL = keep */);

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

/* Digital signatures (module: signatures). Write the signed bytes as-is: re-saving breaks them. */
NexPdfBytes nexpdf_sign_pades(const NexPdfDocument *doc, const char *signer, const char *reason, const char *location);
char *nexpdf_verify_signatures_json(const uint8_t *data, size_t len);
/* Production signatures. options_json: {"name","reason","location","contact","field","tsa_url",
   "ltv":true,"appearance":{"page":0,"rect":[llx,lly,urx,ury],"ink":"x,y;x,y|...","text":"..."}}.
   p12 NULL = new self-signed certificate. Wrong password: empty result, last error "incorrect password". */
char *nexpdf_pkcs12_info_json(const uint8_t *data, size_t len, const char *password);
NexPdfBytes nexpdf_sign_pkcs12(const NexPdfDocument *doc, const uint8_t *p12, size_t p12_len, const char *password, const char *options_json);
NexPdfBytes nexpdf_add_ltv(const uint8_t *data, size_t len);
/* External signing (HSM, smart card, cloud KMS, signing service), in two steps that need no
 * state in between. cert: signer certificate in PEM or DER, optionally followed by its chain.
 * 1. nexpdf_prepare_external_signature -> PDF with an empty signature (options as for
 *    nexpdf_sign_pkcs12: name, reason, location, field, appearance).
 * 2. nexpdf_external_signature_data -> bytes to sign (DER signed attributes; sign their
 *    SHA-256 on devices that take a digest).
 * 3. nexpdf_complete_external_signature -> signed PDF. algorithm: 0 RSA PKCS#1 v1.5 SHA-256,
 *    1 ECDSA SHA-256 (DER or raw r||s). options: {"tsa_url":"…","ltv":true}. */
NexPdfBytes nexpdf_prepare_external_signature(const NexPdfDocument *doc, const uint8_t *cert, size_t cert_len,
                                              const char *options_json);
NexPdfBytes nexpdf_external_signature_data(const uint8_t *prepared, size_t len, const uint8_t *cert, size_t cert_len);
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

#ifdef __cplusplus
}
#endif

#endif /* NEXPDF_H */
