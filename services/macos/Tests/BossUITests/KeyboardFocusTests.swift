import Testing

/// Tests that put a field in a window and wait for it to take the keyboard. Only one window can
/// hold it, so they run one at a time.
@Suite(.serialized) struct KeyboardFocusTests {}
