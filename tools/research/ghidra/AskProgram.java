// Answers simple questions about a program, for research tasks. Each answer starts with "=== " and its address.
//@category Research
import java.util.ArrayList;
import java.util.HashMap;
import java.util.List;
import java.util.Map;

import ghidra.app.decompiler.ClangLine;
import ghidra.app.decompiler.ClangToken;
import ghidra.app.decompiler.DecompInterface;
import ghidra.app.decompiler.DecompileResults;
import ghidra.app.decompiler.PrettyPrinter;
import ghidra.app.script.GhidraScript;
import ghidra.program.model.address.Address;
import ghidra.program.model.listing.Data;
import ghidra.program.model.listing.DataIterator;
import ghidra.program.model.listing.Function;
import ghidra.program.model.listing.Instruction;
import ghidra.program.model.symbol.RefType;
import ghidra.program.model.symbol.Reference;

public class AskProgram extends GhidraScript {
	private static final int SECONDS = 60;
	private static final int MOST = 400;
	private static final int AROUND = 15;

	private final StringBuilder out = new StringBuilder();
	// The functions shown in full so far, each with the address it was shown under.
	private final Map<Address, String> shown = new HashMap<>();

	@Override
	public void run() throws Exception {
		String[] args = getScriptArgs();
		String question = args[1];
		List<String> about = new ArrayList<>();
		for (int i = 2; i < args.length; i++) {
			about.add(args[i]);
		}
		if (question.equals("functions")) {
			listFunctions(about);
		} else if (question.equals("strings")) {
			listStrings(about);
		} else if (question.equals("show")) {
			showAll(about);
		} else if (question.equals("callers")) {
			listCallers(about);
		} else {
			throw new IllegalArgumentException("ask one of: functions, strings, show, callers");
		}
		java.nio.file.Files.writeString(java.nio.file.Path.of(args[0]), out);
	}

	private boolean wanted(String text, List<String> words) {
		for (String word : words) {
			if (!text.toLowerCase().contains(word.toLowerCase())) {
				return false;
			}
		}
		return true;
	}

	private void listFunctions(List<String> words) {
		int found = 0;
		for (Function f : currentProgram.getFunctionManager().getFunctions(true)) {
			if (wanted(f.getName(), words) && found++ < MOST) {
				out.append("0x").append(f.getEntryPoint()).append(' ').append(f.getPrototypeString(false, false)).append('\n');
			}
		}
		tellRest(found);
	}

	private void listStrings(List<String> words) {
		int found = 0;
		DataIterator all = currentProgram.getListing().getDefinedData(true);
		while (all.hasNext()) {
			Data data = all.next();
			if (!data.hasStringValue() || !wanted(String.valueOf(data.getValue()), words) || found++ >= MOST) {
				continue;
			}
			out.append("0x").append(data.getAddress()).append(" \"").append(oneLine(data)).append("\" used at");
			for (Reference ref : getReferencesTo(data.getAddress())) {
				out.append(" 0x").append(ref.getFromAddress());
			}
			out.append('\n');
		}
		tellRest(found);
	}

	private String oneLine(Data data) {
		return String.valueOf(data.getValue()).replace("\r", "\\r").replace("\n", "\\n");
	}

	private void tellRest(int found) {
		if (found > MOST) {
			out.append("(").append(found - MOST).append(" more: add a word to narrow it down)\n");
		}
	}

	private void listCallers(List<String> addresses) {
		for (String text : addresses) {
			out.append("=== ").append(text).append('\n');
			Function called = functionAt(text);
			if (called == null) {
				continue;
			}
			for (Reference ref : getReferencesTo(called.getEntryPoint())) {
				Function from = getFunctionContaining(ref.getFromAddress());
				if (from != null) {
					out.append("0x").append(ref.getFromAddress()).append(" in ").append(from.getName()).append('\n');
				}
			}
		}
	}

	private void showAll(List<String> addresses) throws Exception {
		DecompInterface decompiler = new DecompInterface();
		decompiler.openProgram(currentProgram);
		for (String text : addresses) {
			out.append("=== ").append(text).append('\n');
			show(decompiler, text);
		}
		decompiler.dispose();
	}

	private void show(DecompInterface decompiler, String text) throws Exception {
		Address at = addressOf(text);
		if (at == null || !currentProgram.getMemory().contains(at)) {
			return;
		}
		Function f = functionAround(at);
		if (f == null) {
			showInstructions(at);
			showData(at);
			return;
		}
		out.append("address ").append(text).append(" is in ").append(f.getName()).append(", which starts at 0x").append(f.getEntryPoint()).append('\n');
		Instruction instruction = getInstructionContaining(at);
		if (instruction != null) {
			out.append("instruction there: ").append(instruction).append('\n');
		}
		DecompileResults result = decompiler.decompileFunction(f, SECONDS, monitor);
		if (result.decompileCompleted()) {
			showPassage(new PrettyPrinter(f, result.getCCodeMarkup(), null).getLines(), at);
			showWhole(f, result, text);
		} else {
			out.append("Ghidra could not decompile it: ").append(result.getErrorMessage()).append('\n');
		}
	}

	// A function is printed in full only once, however many addresses in it are asked for.
	private void showWhole(Function f, DecompileResults result, String text) {
		String before = shown.putIfAbsent(f.getEntryPoint(), text);
		if (before != null) {
			out.append("the whole function stands under ").append(before).append('\n');
			return;
		}
		out.append("the whole function:\n");
		out.append(result.getDecompiledFunction().getC().strip()).append('\n');
	}

	// Code that is reached only through a table has no function in Ghidra's analysis. It gets one for this
	// answer; the program is open for reading only, so nothing of it is kept.
	private Function functionAround(Address at) {
		Function f = getFunctionContaining(at);
		Instruction first = f == null ? startOfCode(getInstructionContaining(at)) : null;
		if (first == null) {
			return f;
		}
		createFunction(first.getAddress(), null);
		return getFunctionContaining(at);
	}

	// The closest instruction at or before the given one where something other than a jump leads to.
	private Instruction startOfCode(Instruction from) {
		for (Instruction i = from; i != null && getFunctionContaining(i.getAddress()) == null; i = i.getPrevious()) {
			for (Reference ref : getReferencesTo(i.getAddress())) {
				RefType type = ref.getReferenceType();
				if (!type.isJump() && !type.isFallthrough()) {
					return i;
				}
			}
		}
		return null;
	}

	private void showInstructions(Address at) {
		Instruction there = getInstructionContaining(at);
		if (there == null) {
			return;
		}
		Instruction i = there;
		int around = linesAround();
		for (int n = 0; n < around && i.getPrevious() != null; n++) {
			i = i.getPrevious();
		}
		out.append("no function is known here; the instructions around the address:\n");
		for (int n = 0; n <= 2 * around && i != null; n++, i = i.getNext()) {
			out.append(i.equals(there) ? "> " : "  ").append("0x").append(i.getAddress()).append(' ').append(i).append('\n');
		}
	}

	// The lines of code around an address come first, so that a long function does not hide them.
	private void showPassage(List<ClangLine> lines, Address at) {
		int there = lineOf(lines, at);
		if (there < 0) {
			return;
		}
		int around = linesAround();
		out.append("the code around the address, which belongs to the line marked with >:\n");
		int last = Math.min(lines.size() - 1, there + around);
		for (int i = Math.max(0, there - around); i <= last; i++) {
			out.append(i == there ? "> " : "  ").append(PrettyPrinter.getText(lines.get(i))).append('\n');
		}
	}

	private int linesAround() {
		String wanted = System.getenv("LINES_AROUND");
		return wanted == null || wanted.isBlank() ? AROUND : Integer.parseInt(wanted.trim());
	}

	// The line that starts closest before the address. Not every instruction has a line of its own.
	private int lineOf(List<ClangLine> lines, Address at) {
		int best = -1;
		Address closest = null;
		for (int i = 0; i < lines.size(); i++) {
			for (ClangToken token : lines.get(i).getAllTokens()) {
				Address start = token.getMinAddress();
				if (start == null || start.compareTo(at) > 0) {
					continue;
				}
				if (closest == null || start.compareTo(closest) > 0) {
					closest = start;
					best = i;
				}
			}
		}
		return best;
	}

	private void showData(Address at) {
		Data data = getDataContaining(at);
		if (data != null) {
			out.append("data: ").append(data).append('\n');
		}
	}

	private Function functionAt(String text) {
		Address at = addressOf(text);
		return at == null ? null : functionAround(at);
	}

	private Address addressOf(String text) {
		return currentProgram.getAddressFactory().getAddress(text.replaceFirst("^0[xX]", ""));
	}
}
