//! Input is opaque to the renderer. Only the owner classifies links, commands
//! and configs, checks duplicates and requests confirmation.
use crate::protocol;
use image::{DynamicImage, GrayImage, ImageDecoder, ImageReader, Limits};
use std::fs::OpenOptions;
use std::io::{Cursor, Read};
use std::path::{Path, PathBuf};
use std::sync::atomic::{AtomicBool, Ordering};

pub(super) const MAX_ITEMS: usize = 8;
const MAX_FILE: u64 = 50 * 1024 * 1024;
pub(super) const MAX_PIXELS: usize = 24 * 1024 * 1024;

#[derive(Clone, Copy, PartialEq, Eq, Debug)]
pub(super) enum Problem {
    #[cfg(target_os = "linux")]
    Picker,
    Open,
    Large,
    Text,
    Image,
    NoCode,
    TooMany,
    Capture,
    Busy,
    Cancelled,
}

#[derive(Default)]
pub(super) struct Batch {
    pub items: Vec<String>,
    pub problem: Option<Problem>,
}

impl Batch {
    fn push(&mut self, text: &str) -> Result<(), Problem> {
        let text = text.trim_start_matches('\u{feff}').trim();
        if text.is_empty() || text.contains('\0') {
            return Err(Problem::Text);
        }
        if text.len() > protocol::MAX_LINE_BYTES || !protocol::import_fits(text) {
            return Err(Problem::Large);
        }
        if !self.items.iter().any(|other| other == text) {
            if self.items.len() >= MAX_ITEMS {
                return Err(Problem::TooMany);
            }
            self.items.push(text.to_owned());
        }
        Ok(())
    }

    fn codes(&mut self, image: &GrayImage) -> Result<(), Problem> {
        let mut decoder = quircs::Quirc::default();
        let mut found = false;
        for code in decoder
            .identify(image.width() as usize, image.height() as usize, image)
            .flatten()
        {
            if let Ok(data) = code.decode() {
                found = true;
                let result = std::str::from_utf8(&data.payload)
                    .map_err(|_| Problem::Text)
                    .and_then(|text| self.push(text));
                if result == Err(Problem::TooMany) {
                    return result;
                }
                if let Err(problem) = result {
                    self.problem = Some(problem);
                }
            }
        }
        if found { Ok(()) } else { Err(Problem::NoCode) }
    }

    fn document(&mut self, bytes: &[u8]) -> Result<(), Problem> {
        if let Ok(format) = image::guess_format(bytes) {
            let mut reader = ImageReader::with_format(Cursor::new(bytes), format);
            let mut limits = Limits::default();
            limits.max_image_width = Some(16384);
            limits.max_image_height = Some(16384);
            limits.max_alloc = Some(128 * 1024 * 1024);
            reader.limits(limits);
            let decoder = reader.into_decoder().map_err(|_| Problem::Image)?;
            let (w, h) = decoder.dimensions();
            if u64::from(w) * u64::from(h) > MAX_PIXELS as u64
                || decoder.total_bytes() > 96 * 1024 * 1024
            {
                return Err(Problem::Large);
            }
            let image = DynamicImage::from_decoder(decoder).map_err(|_| Problem::Image)?;
            return self.codes(&image.into_luma8());
        }
        self.push(&decode(bytes)?)
    }
}

// Decode BOM-marked configs without lossy substitution in credentials.
fn decode(bytes: &[u8]) -> Result<String, Problem> {
    if bytes.len() > 4 * protocol::MAX_LINE_BYTES + 4 {
        return Err(Problem::Large);
    }
    let text = match bytes {
        [0xff, 0xfe, 0, 0, rest @ ..] | [0, 0, 0xfe, 0xff, rest @ ..] => {
            let (words, tail) = rest.as_chunks::<4>();
            if !tail.is_empty() {
                return Err(Problem::Text);
            }
            let read = if bytes[0] == 0xff {
                u32::from_le_bytes
            } else {
                u32::from_be_bytes
            };
            words
                .iter()
                .map(|word| char::from_u32(read(*word)).ok_or(Problem::Text))
                .collect::<Result<String, _>>()?
        }
        [0xff, 0xfe, rest @ ..] | [0xfe, 0xff, rest @ ..] => {
            let (words, tail) = rest.as_chunks::<2>();
            if !tail.is_empty() {
                return Err(Problem::Text);
            }
            let read = if bytes[0] == 0xff {
                u16::from_le_bytes
            } else {
                u16::from_be_bytes
            };
            char::decode_utf16(words.iter().map(|word| read(*word)))
                .collect::<Result<String, _>>()
                .map_err(|_| Problem::Text)?
        }
        _ => std::str::from_utf8(bytes)
            .map_err(|_| Problem::Text)?
            .to_owned(),
    };
    let sample = &text.as_bytes()[..text.len().min(8192)];
    let controls = sample
        .iter()
        .filter(|&&b| b < 32 && !matches!(b, 9..=13 | 27))
        .count();
    if controls * 20 > sample.len() {
        return Err(Problem::Text);
    }
    Ok(text)
}

fn read_file(path: &Path) -> Result<Vec<u8>, Problem> {
    if !path.is_absolute() {
        return Err(Problem::Open);
    }
    let mut options = OpenOptions::new();
    options.read(true);
    #[cfg(unix)]
    {
        use std::os::unix::fs::OpenOptionsExt;
        // A replaced file must not follow a link or block a worker on a FIFO.
        options.custom_flags(libc::O_NOFOLLOW | libc::O_NONBLOCK);
    }
    #[cfg(windows)]
    {
        use std::os::windows::fs::OpenOptionsExt;
        use std::path::{Component, Prefix};
        let Some(Component::Prefix(prefix)) = path.components().next() else {
            return Err(Problem::Open);
        };
        if !matches!(prefix.kind(), Prefix::Disk(_) | Prefix::VerbatimDisk(_)) {
            return Err(Problem::Open);
        }
        options.custom_flags(0x0020_0000); // FILE_FLAG_OPEN_REPARSE_POINT
    }
    let meta = path.symlink_metadata().map_err(|_| Problem::Open)?;
    if !meta.is_file() {
        return Err(Problem::Open);
    }
    let file = options.open(path).map_err(|_| Problem::Open)?;
    let opened = file.metadata().map_err(|_| Problem::Open)?;
    if !opened.is_file() {
        return Err(Problem::Open);
    }
    if opened.len() > MAX_FILE {
        return Err(Problem::Large);
    }
    let mut bytes = Vec::new();
    file.take(MAX_FILE + 1)
        .read_to_end(&mut bytes)
        .map_err(|_| Problem::Open)?;
    if bytes.len() as u64 > MAX_FILE {
        return Err(Problem::Large);
    }
    Ok(bytes)
}

pub(super) fn files(paths: Vec<PathBuf>, cancelled: &AtomicBool) -> Result<Batch, Problem> {
    if paths.len() > MAX_ITEMS {
        return Err(Problem::TooMany);
    }
    let mut batch = Batch::default();
    for path in paths {
        if cancelled.load(Ordering::Acquire) {
            return Err(Problem::Cancelled);
        }
        match read_file(&path).and_then(|bytes| batch.document(&bytes)) {
            Ok(()) => (),
            Err(Problem::TooMany) => return Err(Problem::TooMany),
            Err(problem) => batch.problem = Some(problem),
        }
    }
    Ok(batch)
}

pub(super) fn screens(images: Vec<GrayImage>, cancelled: &AtomicBool) -> Result<Batch, Problem> {
    if images.is_empty() {
        return Err(Problem::Capture);
    }
    let mut batch = Batch::default();
    for image in images {
        if cancelled.load(Ordering::Acquire) {
            return Err(Problem::Cancelled);
        }
        match batch.codes(&image) {
            Err(Problem::NoCode) | Ok(()) => (),
            Err(problem) => return Err(problem),
        }
    }
    if batch.items.is_empty() {
        return Err(batch.problem.unwrap_or(Problem::NoCode));
    }
    Ok(batch)
}

#[cfg(test)]
mod tests {
    use super::*;
    use image::{ImageFormat, Luma};

    // Version 1 test symbol generated by the repository's qrcodegen encoder.
    fn qr() -> GrayImage {
        let rows: [u32; 21] = [
            0x1fd17f, 0x105f41, 0x174e5d, 0x175f5d, 0x17575d, 0x105341, 0x1fd57f, 0x000000,
            0x02413b, 0x14272f, 0x0bd50d, 0x0e2d4a, 0x1ed8bb, 0x001e6d, 0x1fca7e, 0x1043f1,
            0x174989, 0x175cdb, 0x174335, 0x104ed0, 0x1fc732,
        ];
        GrayImage::from_fn(29 * 6, 29 * 6, |x, y| {
            let (x, y) = (x / 6, y / 6);
            let black = (4..25).contains(&x)
                && (4..25).contains(&y)
                && rows[(y - 4) as usize] & (1 << (24 - x)) != 0;
            Luma([if black { 0 } else { 255 }])
        })
    }

    #[test]
    fn png_is_recognized_from_content_and_decoded() {
        let mut bytes = Cursor::new(Vec::new());
        qr().write_to(&mut bytes, ImageFormat::Png).unwrap();
        let mut batch = Batch::default();
        batch.document(bytes.get_ref()).unwrap();
        assert_eq!(batch.items, ["fixture"]);
        assert_eq!(batch.document(&bytes.get_ref()[..16]), Err(Problem::Image));
    }

    #[test]
    fn screens_deduplicate_and_respect_cancellation() {
        let blank = GrayImage::new(72, 72);
        assert!(matches!(
            screens(vec![], &false.into()),
            Err(Problem::Capture)
        ));
        assert!(matches!(
            screens(vec![blank.clone()], &false.into()),
            Err(Problem::NoCode)
        ));
        assert!(matches!(
            screens(vec![qr()], &true.into()),
            Err(Problem::Cancelled)
        ));
        let batch = screens(vec![blank, qr(), qr()], &false.into()).unwrap();
        assert_eq!(batch.items, ["fixture"]);
    }

    #[test]
    fn text_keeps_document_boundaries_and_never_dispatches_commands() {
        let mut batch = Batch::default();
        batch.document(b"\xef\xbb\xbf  a\nb \n").unwrap();
        batch.document(b"\xff\xfec\0d\0").unwrap();
        batch.document(b"\xfe\xff\0e\0f").unwrap();
        batch.document(b"\0\0\xfe\xff\0\0\0g").unwrap();
        batch.document(b"confirm").unwrap();
        batch.document(b"scanqr").unwrap();
        batch.document(b"confirm").unwrap();
        assert_eq!(batch.items, ["a\nb", "cd", "ef", "g", "confirm", "scanqr"]);
        for bytes in [
            b"\x00".as_slice(),
            b"\x01\x02",
            b"\xff\xfe\x01",
            b"\xfe\xff\xd8\0",
            b"\xfe",
            b" \t",
        ] {
            assert_eq!(batch.document(bytes), Err(Problem::Text));
        }
    }

    #[test]
    fn bounds_include_json_escaping_and_never_truncate() {
        let mut batch = Batch::default();
        for ch in ['"', '\\', 'x'] {
            let raw = ch.to_string().repeat(if ch == 'x' {
                protocol::MAX_LINE_BYTES
            } else {
                protocol::MAX_LINE_BYTES / 2
            });
            assert_eq!(batch.push(&raw), Err(Problem::Large));
        }
        assert!(batch.items.is_empty());
        for i in 0..MAX_ITEMS {
            batch.push(&i.to_string()).unwrap();
        }
        assert_eq!(batch.push("extra"), Err(Problem::TooMany));
        assert!(matches!(
            files(vec![PathBuf::new(); MAX_ITEMS + 1], &false.into()),
            Err(Problem::TooMany)
        ));
        assert!(matches!(
            files(vec![PathBuf::new()], &true.into()),
            Err(Problem::Cancelled)
        ));
    }

    #[test]
    fn reads_regular_files_only() {
        let dir = std::env::temp_dir().join(format!("crown-input-{}", std::process::id()));
        std::fs::create_dir(&dir).unwrap();
        let path = dir.join("config");
        std::fs::write(&path, "fixture").unwrap();
        assert_eq!(read_file(&dir), Err(Problem::Open));
        assert_eq!(read_file(Path::new("relative")), Err(Problem::Open));
        #[cfg(unix)]
        {
            let link = dir.join("link");
            std::os::unix::fs::symlink(&path, &link).unwrap();
            assert_eq!(read_file(&link), Err(Problem::Open));
            assert_eq!(read_file(Path::new("/dev/null")), Err(Problem::Open));
        }
        let batch = files(vec![dir.clone(), path.clone()], &false.into()).unwrap();
        assert_eq!(batch.items, ["fixture"]);
        assert_eq!(batch.problem, Some(Problem::Open));
        std::fs::File::create(&path)
            .unwrap()
            .set_len(MAX_FILE + 1)
            .unwrap();
        assert_eq!(read_file(&path), Err(Problem::Large));
        std::fs::remove_dir_all(dir).unwrap();
    }
}
