const flagPattern = /^[A-Za-z][A-Za-z0-9_-]{0,31}\{[^\s{}]{1,220}\}$/;

export const FLAG_FORMAT_MESSAGE = "Flag 格式不正确。请使用 flag{...}（或题目指定的 PREFIX{...}）形式，且不要包含空格、换行或额外花括号。";

/**
 * Flags are case-sensitive. This check only rejects malformed input before it
 * reaches the API; the server repeats the validation and remains authoritative.
 */
export function isValidFlagFormat(value: string): boolean {
  return value.length <= 255 && flagPattern.test(value);
}
