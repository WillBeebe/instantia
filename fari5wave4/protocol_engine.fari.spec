generator hex_lens
    kind int_range
    output Int64
    min_int 0
    max_int 80
end

property lower_hex_len_exact
    forall k: Int64 from hex_lens
    invariant spec_hex_len_ok(k)
    max_cases 32
    shrink_max_steps 8
end

scenario protocol_core_checks
    entry valid_sha256_hex
    seed 42
    event at 0ms call "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
    assert hex64_ok valid_sha256_hex("0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef") == true
    assert hex64_upper valid_sha256_hex("0123456789ABCDEF0123456789abcdef0123456789abcdef0123456789abcdef") == false
    assert smaller_len is_smaller_finding("ab", "abc") == true
    assert smaller_lex is_smaller_finding("aa", "ab") == true
    assert plan_ok spec_plan_ok(false) == true
    assert plan_dup spec_plan_ok(true) == false
    assert verdict_confirmed spec_verdict_smallest() == 1
    assert verdict_inconc spec_verdict_inconc() == true
    assert hist_label_ok valid_history_label("abc-123", true) == true
    assert hist_label_ws valid_history_label(" abc", true) == false
    assert hist_parents_ok spec_hist_parents_len() == 1
    assert cal_stamp_ok spec_cal_stamp_ok("2026-03-01T00:00:00+02:00") == true
    assert cal_stamp_leap_bad spec_cal_stamp_ok("2025-02-29T00:00:00+00:00") == false
    assert cal_probes_len spec_cal_probes_len("2026-03-01T12:00:00-05:00") == 37
    assert cal_west_clk spec_cal_west_clk_ok("2026-03-01T12:00:00-05:00", "19:00:00") == true
    assert settle_ok spec_settle_ok("0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef", 10) == true
    assert settle_empty spec_settle_ok("0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef", 0) == false
end
