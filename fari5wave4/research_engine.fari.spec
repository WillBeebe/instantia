generator encode_cases
    kind int_range
    output Int64
    min_int 0
    max_int 10
end

property encode_always_69
    forall n: Int64 from encode_cases
    invariant spec_encode_len(n) == 69
    max_cases 16
    shrink_max_steps 4
end

scenario research_core_checks
    entry valid_repo_alias
    seed 42
    event at 0ms call "instantia"
    assert repo_ok valid_repo_alias("instantia") == true
    assert repo_bad valid_repo_alias("bad/name") == false
    assert enc_69 spec_encode_len(1) == 69
    assert split_ok spec_split_ok() == true
    assert scores_ok spec_scores_perfect() == true
    assert quant_ok spec_quantile_mid() == true
    assert cite_cnt spec_citations_count("see abcdef1 and deadbeef1234 and nothex12345") == 2
    assert link_cnt spec_link_mentions_count() == 1
    assert md_cnt spec_md_count() == 2
    assert day_ok spec_matrix_day_ok("2026-02-28T10:00:00Z") == true
    assert day_bad spec_matrix_day_ok("2025-02-29T10:00:00Z") == false
    assert src_ok is_known_source("codex") == true
    assert src_bad is_known_source("unknown") == false
    assert brier_ok spec_brier_cmp_ok() == true
    assert ctx_pref has_context_prefix("  <environment_context>hi") == true
    assert ctx_none has_context_prefix("hello world") == false
    assert src_gen_b5 spec_sources_genesis_b5_ok() == true
end
