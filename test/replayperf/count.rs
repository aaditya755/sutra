// SAFETY: the caller lends a nonempty Go byte slice only for this call.
// No references escape and the buffer is never mutated.
#[unsafe(no_mangle)]
pub unsafe extern "C" fn count_steps(ptr: *const u8, len: usize) -> usize {
    let data = unsafe { std::slice::from_raw_parts(ptr, len) };
    data.windows(6).filter(|w| *w == b"\"seq\":").count()
}
