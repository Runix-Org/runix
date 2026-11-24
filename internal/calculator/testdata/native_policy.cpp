// Compile the real bridge in this private process so definition dependency
// fixtures do not require production mutation APIs or user definition files.
#include "../native/bridge.cpp"
#include <iostream>

namespace {
bool expect(uint64_t token, const char *input, int outcome, const char *answer = nullptr,
            uint64_t late_cancel = 0, uint32_t syntax = 0) {
    runix_calculator_begin(token);
    if (late_cancel) runix_calculator_cancel(late_cancel);
    runix_calculator_result result{};
    runix_calculator_evaluate(token, input, &result);
    const bool correct = result.outcome == outcome && (result.syntax & syntax) == syntax &&
        (!answer || (result.answer && std::strcmp(result.answer, answer) == 0));
    if (!correct) std::cerr << input << ": outcome=" << result.outcome << ", answer="
                            << (result.answer ? result.answer : "<empty>") << '\n';
    runix_calculator_result_release(&result);
    return correct;
}
}

int main() {
    char *error = nullptr;
    if (runix_calculator_open(nullptr, &error) != 0) {
        std::cerr << (error ? error : "Native open failed") << '\n';
        runix_calculator_release(error);
        return 1;
    }
    auto &calculator = *instance_owner;
    auto *save = calculator.getFunctionById(FUNCTION_ID_SAVE);
    save->addName("native_alias_save");
    calculator.addFunction(new UserFunction("", "nativeunsafe", "save(7,native_written)", false, 0));
    calculator.addFunction(new UserFunction("", "nativeindirect", "nativeunsafe()", false, 0));
    calculator.addFunction(new UserFunction("", "nativecyclea",
        "nativecycleb()+save(7,native_written)", false, 0));
    calculator.addFunction(new UserFunction("", "nativecycleb", "nativecyclea()", false, 0));
    auto *subfunction = new UserFunction("", "nativesub", "\\1", false, 0);
    subfunction->addSubfunction("save(7,native_written)", true);
    calculator.addFunction(subfunction);
    auto *condition = new UserFunction("", "nativecondition", "\\x", false, 1);
    condition->setCondition("save(7,native_written)");
    calculator.addFunction(condition);
    auto *argument = new Argument();
    argument->setCustomCondition("save(7,native_written)");
    auto *conditional_argument = new UserFunction("", "nativeargument", "\\x", false, 1);
    conditional_argument->setArgumentDefinition(1, argument);
    calculator.addFunction(conditional_argument);
    auto *default_argument = new UserFunction("", "nativedefault", "\\x", false, 0, "", "", 1);
    default_argument->setDefaultValue(1, "save(7,native_written)");
    calculator.addFunction(default_argument);
    calculator.addVariable(new KnownVariable("", "nativeunsafevar", "nativeindirect()", "", false));
    auto *meter = calculator.getActiveUnit("m");
    calculator.addUnit(new AliasUnit("", "nativeunsafeunit", "", "", "", meter,
                                     "save(7,native_written)", 1, "", false));
    calculator.addUnit(new AliasUnit("", "nativeinverseunit", "", "", "", meter,
                                     "2", 1, "save(7,native_written)", false));
    calculator.addFunction(new UserFunction("", "nativesafe", "\\x+1", false, 1));
    calculator.addUnit(new AliasUnit("", "nativesafeunit", "", "", "", meter, "2", 1, "", false));
    calculator.getFunctionById(FUNCTION_ID_RAND)->addName("native_random_alias");
    calculator.getFunctionById(FUNCTION_ID_TIME)->addName("native_clock_alias");
    calculator.addFunction(new UserFunction("", "nativerandom", "rand(1)", false, 0));
    calculator.addFunction(new UserFunction("", "nativedate", "year(today)", false, 0));
    calculator.addFunction(new UserFunction("", "nativerandomunsafe",
        "rand(1)+save(7,native_written)", false, 0));
    calculator.addFunction(new UserFunction("", "nativedateunsafe",
        "addDays(save(7,native_written),1)", false, 0));
    calculator.addFunction(new UserFunction("", "nativeuptime", "timestamp(now)+uptime", false, 0));
    auto *random_default = new UserFunction("", "nativerandomdefault", "\\x", false, 0, "", "", 1);
    random_default->setDefaultValue(1, "rand(1)");
    calculator.addFunction(random_default);
    auto *date_default = new UserFunction("", "nativedatedefault", "year(\\x)", false, 0, "", "", 1);
    date_default->setDefaultValue(1, "date(2024,2,29)");
    calculator.addFunction(date_default);
    // A recognized currency whose relation has no usable rate must not become
    // a numeric card merely because native parsing/evaluation succeeded.
    calculator.addUnit(new AliasUnit("", "nativemissingrate", "", "", "",
        calculator.getActiveUnit("EUR"), "undefined", 1, "", false));
    policy.build(calculator);
    bool correct = true;
    uint64_t token = 1;
    for (const char *input : {"native_alias_save(7,native_written)", "sqrt(nativeindirect())",
         "nativecyclea()", "nativecycleb()", "nativesub()", "nativecondition(1)",
         "nativeargument(1)", "nativedefault()", "nativeunsafevar+1",
         "1 nativeunsafeunit to m", "1 nativeinverseunit to m",
         "native_alias_save(7,native_written) to hex", "nativeindirect() to bin",
         "nativeunsafevar to base 3", "1 nativeunsafeunit to oct",
         "hex(\"save(7,native_written)\") to dec", "nativerandomunsafe()", "nativedateunsafe()",
         "nativeuptime()", "addDays(native_alias_save(7,native_written),1)",
         "timestamp(nativeunsafevar)", "montecarlo(nativeindirect(),0,1,16,x)"}) {
        correct = expect(token++, input, RUNIX_UNSAFE) && correct;
    }
    correct = expect(token++, "nativesafe(4)", RUNIX_OK, "5") && correct;
    correct = expect(token++, "1 nativesafeunit to m", RUNIX_OK, "2 m") && correct;
    correct = expect(token++, "native_random_alias(1)", RUNIX_OK, "1") && correct;
    correct = expect(token++, "nativerandom()", RUNIX_OK, "1") && correct;
    correct = expect(token++, "nativerandomdefault()", RUNIX_OK, "1") && correct;
    correct = expect(token++, "nativedatedefault()", RUNIX_OK, "2024") && correct;
    correct = expect(token++, "nativedate()", RUNIX_OK) && correct;
    correct = expect(token++, "native_clock_alias()", RUNIX_OK, nullptr, 0,
        RUNIX_SYNTAX_FUNCTION) && correct;
    correct = expect(token++, "255 to hex", RUNIX_OK, "FF (base 16)", 0,
        RUNIX_SYNTAX_CONVERSION) && correct;
    correct = expect(token++, "255 to hex save(7,native_written)", RUNIX_INVALID) && correct;
    correct = expect(token++, "255 to base nativeunsafe()", RUNIX_INVALID) && correct;
    correct = expect(token++, "1 nativemissingrate to EUR", RUNIX_OK, "EUR * undefined", 0,
        RUNIX_SYNTAX_CURRENCY | RUNIX_SYNTAX_MISSING_RATES) && correct;
    correct = expect(token++, "1 EUR to nativemissingrate", RUNIX_OK, "nativemissingrate 1 / undefined", 0,
        RUNIX_SYNTAX_CURRENCY | RUNIX_SYNTAX_MISSING_RATES) && correct;
    if (calculator.getActiveVariable("native_written")) {
        std::cerr << "A rejected expression changed calculator definitions\n";
        correct = false;
    }
    const auto started = std::chrono::steady_clock::now();
    // Deterministic late cancellation while a different token is already active.
    correct = expect(1000, "sum(sqrt(x),1,1000000000,x)", RUNIX_TIMEOUT, nullptr, token - 1) && correct;
    correct = expect(1001, "2+3", RUNIX_OK, "5", 1000) && correct;
    const auto elapsed = std::chrono::duration_cast<std::chrono::milliseconds>(
        std::chrono::steady_clock::now() - started).count();
    std::cout << "definition closure and late-token isolation: " << (correct ? "pass" : "fail")
              << "; expensive timeout=" << elapsed << " ms\n";
    runix_calculator_close();
    return correct ? 0 : 1;
}
