package explore;

import java.lang.reflect.Field;
import java.lang.reflect.Method;

/** Private API by name. The agent has opened it to this process. */
final class Hidden {
    static Object get(Object of, String field) throws ReflectiveOperationException {
        return field(of.getClass(), field).get(of);
    }

    static void set(Object of, String field, Object to) throws ReflectiveOperationException {
        field(of.getClass(), field).set(of, to);
    }

    private static Field field(Class<?> c, String name) throws NoSuchFieldException {
        for (; c != null; c = c.getSuperclass()) {
            try {
                Field f = c.getDeclaredField(name);
                f.setAccessible(true);
                return f;
            } catch (NoSuchFieldException e) {
                // look further up
            }
        }
        throw new NoSuchFieldException(name);
    }

    /** Calls a method that takes nothing. */
    static Object call(Object of, String method) throws ReflectiveOperationException {
        return of.getClass().getMethod(method).invoke(of);
    }

    /** Calls a static method that takes nothing. */
    static Object of(String cls, String method) throws ReflectiveOperationException {
        Method m = Class.forName(cls).getDeclaredMethod(method);
        m.setAccessible(true);
        return m.invoke(null);
    }

    private Hidden() {}
}
